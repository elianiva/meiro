package main

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/elianiva/meiro/internal/artwork"
	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/cookies"
	"github.com/elianiva/meiro/internal/discordrpc"
	"github.com/elianiva/meiro/internal/history"
	"github.com/elianiva/meiro/internal/lru"
	"github.com/elianiva/meiro/internal/lyrics"
	"github.com/elianiva/meiro/internal/mcpcontrol"
	"github.com/elianiva/meiro/internal/playerjs"
	"github.com/elianiva/meiro/internal/posthog"
	"github.com/elianiva/meiro/internal/proc"
	"github.com/elianiva/meiro/internal/report"
	"github.com/elianiva/meiro/internal/sentry"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/internal/ytdlp"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/player"
	"github.com/elianiva/meiro/systemmedia"
	"github.com/elianiva/meiro/youtube"
)

type app struct {
	mcp                                  *mcpcontrol.Server
	mcpSearch, mcpAdd, mcpPlayback       mcpcontrol.Limiter
	mcpLocal, mcpRatings, mcpCollections mcpcontrol.Limiter
	mcpLibrary                           mcpLibraryState
	playlistWriting                      map[string]int
	mcpSearchCache                       *lru.Cache[string, youtube.MusicItem]
	mcpError                             string
	mcpAdvanced                          bool
	mcpLastTool                          string
	mcpLastAt                            time.Time
	mcpLastFailed                        bool

	desktop      *desktop
	router       *ui.Router
	player       *player.Player
	media        systemmedia.Session
	discord      *discordrpc.Session
	thumbs       *artwork.Cache
	displayScale float32

	run           func(work func())
	post          func(fn func()) // queues fn for the main thread
	sleep         func(ctx context.Context, delay time.Duration) error
	openURL       func(url string) error
	keepRunning   func(reason string) func()
	capture       func(event string, properties map[string]any) error
	sendCrash     func(crash sentry.Crash) error
	bundled       func(name string) bool
	notifications func() bool

	settings     settings.Settings
	saver        settings.Writer
	settingsSeen []byte
	colors       *m3.Colors
	colorsPath   string
	colorsSeen   []byte
	playSave     playbackSave

	account       accountState
	scrobble      scrobbler
	keyboard      keyboardState
	palette       *command.State
	openPath      func(path string) error
	hasPremium    func(ctx context.Context, cookie string, onCookies func(string)) (bool, error)
	logsDir       string
	notice        string // the last message shown as a toast; set it with a.say
	noticeSeq     uint64
	noticeShown   uint64
	noticeHelp    bool // set before a.say: the toast offers "Learn more"
	noticePremium bool // set before a.say: the toast offers "Turn on"

	theme themeState

	// t holds the topics: counters that wake the regions of the window
	// reading them (see topic.go). hints is true while the shortcut keys
	// are held long enough to show their badges.
	t     topics
	hints *ui.Signal[bool]
	// pos is the playback position in seconds and vol the volume (0-100):
	// the values that change every tick, bound straight to the elements
	// showing them. a.scrub and a.volume stay the plain truth; write them
	// with a.setPos and a.setVol, which keep the signals in step.
	pos, vol   *ui.Signal[float64]
	engine     *ui.Signal[engineState]
	artPending atomic.Bool
	// loc is the location the page region shows. It follows the router
	// once a.onNavigate has run for it. th is the m3 theme, a memo of the
	// settings, the dynamic colour and the system appearance. crashShown: a
	// crash dialog region exists in the view.
	loc        *ui.Signal[string]
	pageShown  string // the location of the page made last, to tell how the next one comes
	th         *ui.Memo[*m3.Theme]
	crashShown bool
	ctx        *ui.Context // the main window's, for timers and the clock outside handlers
	pullTimer  func()

	page                           *ui.Signal[*pageData]
	location                       string
	routed                         routed
	pageLoad                       task
	pageMore                       task
	pageSimilar                    task
	restOf                         *pageData // the page whose later songs pageSimilar reads
	pages                          *lru.Cache[string, *pageData]
	details                        *lru.Cache[string, detail]
	carousels                      *lru.Cache[string, *m3.CarouselState]
	detailCompact                  *ui.Signal[bool]
	listWidth                      *ui.Signal[float32] // the page list's width, for the grid and the hero
	pull                           pullState
	swipeMods                      ui.Modifiers
	search                         searchState
	searchField, detailSearchField ui.Element
	settingsSearch                 settingsSearchState
	writing                        map[string]bool
	detailFilter                   string
	detailSearchOpen               bool
	detailSearchHadFocus           bool
	detailSort                     playlistSort
	detailSortOpen                 bool
	menu                           itemMenu
	cover                          cardCover
	coversMade                     int
	playerCover                    coverState
	miniCover                      coverState

	crash          *ui.Signal[*crashState]
	toolHelp       *ui.Signal[*toolHelpState]
	newPlaylist    *ui.Signal[*newPlaylistState]
	deletePlaylist *ui.Signal[*deletePlaylistState]
	addToPlaylist  *ui.Signal[*addToPlaylistState]
	privacy        privacyState

	knownPlaylists knownPlaylists
	// rated has the ratings given since the rest of a playlist was asked for,
	// which that answer may not know.
	rated map[string]youtube.LikeStatus

	playback
	aiFilter   aiFilterState
	nowPlaying nowPlayingState
	notch      notchState

	home homeStore
	// homeSettling is on for a moment after a new Home took the place of the
	// one shown: see homeSettle.
	homeSettling *ui.Signal[bool]

	historyPath         string
	blockedVersion      *ui.Signal[uint64] // counts blocked-artist changes, so the rows are built again
	history             *ui.Signal[[]history.Entry]
	historyRev          *ui.Signal[int] // changes whenever the plays or the account history do
	historyLoaded       *ui.Signal[bool]
	historyLoading      bool
	historyDiscard      bool
	confirmClearHistory *ui.Signal[bool]
	historyWriter       history.Writer
	historyRemote       remoteHistoryState
	statsRangeDays      int

	downloads downloads
	local     localPlaylists

	audioCacheMu       sync.RWMutex
	audioCache         *audio.Cache
	audioAuth          audioAuth
	traces             resolveTraces
	playerJS           *playerjs.Solver
	anonymousBans      anonymousBans
	nerd               *ui.Signal[bool]
	playing            playingAudio
	retiredAudioCaches []*audio.Cache
	cacheSongsText     string
	cacheLimitError    string
	cacheDirectoryText string
	cacheDirError      string
	report             task
	reportError        string
	tools              report.Info
	toolsLoaded        bool
	toolsLookup        task

	eqApplied  [player.EQBandCount]float64
	eqDebounce task

	lyricsSource   lyrics.Source
	lyricsPrefetch task
	collectInfo    func(ctx context.Context, app string) report.Info

	stop         chan struct{}
	stopOnce     sync.Once
	shutdownOnce sync.Once
}

func newApp() *app {
	a := &app{
		router:         ui.NewRouter(routeByID(routeHome).path("")),
		player:         player.New(playerOptions()...),
		settings:       settings.Defaults(),
		openURL:        mygo.Shell.OpenExternal,
		keepRunning:    mygo.Power.KeepRunning,
		bundled:        proc.Bundled,
		nowPlaying:     nowPlayingState{open: ui.NewSignal(false), closing: ui.NewSignal(false), tab: ui.NewSignal(tabQueue), queueOnly: ui.NewSignal(false), miniOpen: ui.NewSignal(false), queueFollow: ui.NewSignal(0), queueDrops: ui.NewSignal(0), queueCursorRev: ui.NewSignal(0), queueSelectionAnchor: -1, queueSelectionCursor: -1, queueSelection: ui.NewSet[string](), lyricsFollow: newLyricFollow(), miniLyricsFollow: newLyricFollow(), lyrics: lyricsState{explain: ui.NewSignal(false)}},
		pages:          lru.New[string, *pageData](pageCacheLimit),
		details:        lru.New[string, detail](pageCacheLimit),
		carousels:      lru.New[string, *m3.CarouselState](pageCacheLimit * 4),
		writing:        make(map[string]bool),
		stop:           make(chan struct{}),
		statsRangeDays: 14,
		swipeMods:      ui.Shift,
		keyboard:       keyboardState{hintDelay: hintDelay},
	}
	a.menu = newItemMenu()
	a.notch = newNotchState()
	a.blockedVersion = ui.NewSignal(uint64(0))
	a.history = ui.NewSignalFunc[[]history.Entry](nil, nil)
	a.historyRev = ui.NewSignal(0)
	a.historyLoaded = ui.NewSignal(false)
	a.confirmClearHistory = ui.NewSignal(false)
	a.crash = ui.NewSignal[*crashState](nil)
	a.page = ui.NewSignal(newPageData())
	a.search = newSearchState()
	a.homeSettling = ui.NewSignal(false)
	a.detailCompact = ui.NewSignal(false)
	a.listWidth = ui.NewSignal(float32(0))
	a.hints = ui.NewSignal(false)
	a.settingsSearch = newSettingsSearch()
	a.loc = ui.NewSignal("")
	a.pos = ui.NewSignal(0.0)
	a.engine = ui.NewSignal(engineState{})
	a.vol = ui.NewSignal(a.settings.Volume)
	a.t = newTopics()
	a.toolHelp, a.newPlaylist = ui.NewSignal[*toolHelpState](nil), ui.NewSignal[*newPlaylistState](nil)
	a.deletePlaylist, a.addToPlaylist = ui.NewSignal[*deletePlaylistState](nil), ui.NewSignal[*addToPlaylistState](nil)
	a.nerd = ui.NewSignal(false)
	a.privacy.ask = ui.NewSignal(false)
	a.palette = command.NewState()
	a.notifications = mygo.NotificationsSupported
	a.scrobble = newScrobbler()
	a.playerJS = playerjs.New(playerjs.Origin)
	a.playback = newPlayback(audio.NewURLs(resolveAudio(youtube.NewClient(youtube.Options{}), a.playerJS, &a.audioAuth, &a.traces, &a.anonymousBans)), a.settings.Volume)
	a.aiFilter = newAIFilter()
	a.traces = newResolveTraces()
	a.cacheSongsText = strconv.Itoa(a.settings.CacheSongs)
	a.run = func(work func()) {
		go func() {
			defer a.recoverBackground("background work")
			work()
		}()
	}
	a.post = func(fn func()) { a.desktop.update(fn) }
	a.sleep = sleep
	if key := posthogKey(); key != "" {
		client := &posthog.Client{Key: key}
		a.capture = client.Capture
	}
	if dsn := sentryDSN(); dsn != "" {
		client, err := sentry.New(dsn, mygo.App.Version())
		if err != nil {
			log.Printf("setting up crash reports: %v", err)
		} else {
			a.sendCrash = client.Capture
		}
	}
	a.hasPremium = ytdlp.HasPremium
	a.openPath = func(path string) error { return a.desktop.openPath(path) }
	a.account = newAccountState(func(auth *youtube.CookieAuth) *youtube.Client {
		return youtube.NewClient(youtube.Options{CookieAuth: auth})
	}, cookies.Sources)
	a.thumbs = artwork.New(&http.Client{Timeout: 30 * time.Second, Transport: youtube.Transport}, a.artLoaded)
	a.collectInfo = report.Collect
	return a
}

// update runs fn on the main thread, where signals are written, the way
// win.Update does for goroutines. Without a window (tests) it runs fn at
// once. A signal fn writes wakes the regions and bindings of every window
// of the app, the mini player and the notch included.
func (a *app) update(fn func()) {
	inner := fn
	fn = func() {
		if a.desktop != nil {
			defer a.recoverMain("updating the window")
		}
		inner()
		a.sync()
	}
	a.post(fn)
}

// on wraps an event handler: it runs fn, then a.sync brings the engine,
// position and volume signals in step with what the handler changed.
func (a *app) on(fn func()) func() {
	return func() {
		fn()
		a.sync()
	}
}

// refresh is the coarse "something changed outside the signals": it wakes
// every region (see touchAll). Prefer a.touch of the topics that changed.
func (a *app) refresh() { a.update(a.touchAll) }

// saveSettings persists a.settings and wakes what shows a setting.
func (a *app) saveSettings() {
	a.saver.Save(&a.settings)
	a.touch(a.t.settings)
}

func (a *app) client() *youtube.Client {
	if s := a.account.session.Peek(); s != nil {
		return s.client
	}
	return a.account.public
}

func (a *app) signedIn() bool { return a.account.session.Peek() != nil }

func (a *app) currentAudioCache() *audio.Cache {
	a.audioCacheMu.RLock()
	defer a.audioCacheMu.RUnlock()
	return a.audioCache
}

func (a *app) replaceAudioCache(cache *audio.Cache) *audio.Cache {
	a.audioCacheMu.Lock()
	defer a.audioCacheMu.Unlock()
	previous := a.audioCache
	if previous != nil && previous != cache {
		a.retiredAudioCaches = append(a.retiredAudioCaches, previous)
	}
	a.audioCache = cache
	return previous
}

func (a *app) closeAudioCaches() {
	a.audioCacheMu.Lock()
	caches := a.retiredAudioCaches
	caches = append(caches, a.audioCache)
	a.retiredAudioCaches, a.audioCache = nil, nil
	a.audioCacheMu.Unlock()
	for _, cache := range caches {
		cache.Close()
	}
}

func sleep(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
