package main

import (
	"runtime/debug"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

// A topic is a counter standing for a group of plain fields of the app (the
// queue, the settings, the account...). MyGo 1.0 views run once and follow
// signals, but the app's state is plain fields that many files mutate. A
// topic is how a mutation wakes what shows the field: the code that changes
// the fields calls a.touch(topic) afterwards, and whatever read the topic
// (a derive, a region's key, a binding) runs again.
//
// Touch on the main thread only: inside a.update, an event handler or a
// Watch's apply. A write wakes the reading windows' regions at once, or as
// the handler returns.
type topic struct{ rev *ui.Signal[uint64] }

func newTopic() *topic { return &topic{rev: ui.NewSignal(uint64(0))} }

// Get reads the topic and follows it. Call it in a binding, a memo, a
// region's key or a Watch's compute, never in a view's body.
func (t *topic) Get() uint64 { return t.rev.Get() }

func (t *topic) bump() { t.rev.Set(t.rev.Peek() + 1) }

// topics are the topics of the app, field by field. A topic wakes only the
// regions and bindings that read it, so touch the narrowest one that
// covers what changed. Add one here when a new part of the state needs it.
type topics struct {
	// theme changes when the m3 theme does: every m3 element holds its
	// colors from the moment it is made, so the regions are made anew.
	theme *topic
	// settings: a.settings (saveSettings touches it) and a.colors.
	settings *topic
	// account: a.account (the session, expired, the sign-in dialog's
	// fields) and a.knownPlaylists.
	account *topic
	// playback: what plays and how, but not where: a.current, a.total,
	// a.shuffle, a.repeat, a.playErr, the mute, the loudness, the up-next
	// state, a.playing. The position and the volume are signals.
	playback *topic
	// queue: a.queue, the queue panel's selection, the up next list.
	queue *topic
	// panel: a.nowPlaying (open, closing, tab, miniOpen, the speed menu,
	// the volume popup) and the mini player's and the notch's own state.
	panel *topic
	// lyrics: a.nowPlaying.lyrics, details and related.
	lyrics *topic
	// library: likes, subscriptions, blocked artists, the AI filter,
	// a.writing: what makes a row or a button look saved or busy.
	library *topic
	// downloads: a.downloads.
	downloads *topic
	// history: a.history and its loading state.
	history *topic
	// search: a.search except the query, which is a signal of its own.
	search *topic
	// menu: a.menu, the open item menu.
	menu *topic
	// dialogs: the state of the dialogs other than the crash dialog:
	// a.newPlaylist, a.deletePlaylist, a.addToPlaylist, a.toolHelp,
	// a.privacy, a.nerd.
	dialogs *topic
	// keyboard: a.keyboard (the key map, recording).
	keyboard *topic
	// tools: a.tools, a.toolsLoaded and the report state.
	tools *topic
	// mcp: the MCP server state.
	mcp *topic
	// art: some thumbnail finished loading. Read it in a memo that picks
	// a bitmap (a.bitmap), never in a region.
	art *topic
	// stats: a.stats and a.statsRangeDays.
	stats *topic
	// crash: a.crash.
	crash *topic
	// notice: a.say.
	notice *topic
	// cache: the cache settings page's fields (cacheSongsText...).
	cache *topic
	// lastfm: the Last.fm scrobbler state.
	lastfm *topic
	// pull: a.pull, the pull to refresh.
	pull *topic
	// page: the page shown (a.page, a.search.pageState): its feed, rows,
	// loading and error. a.sync touches it while a.page.rowsDirty is set
	// and when the page, its loading state or its error change.
	page *topic

	all []*topic
}

func newTopics() topics {
	var t topics
	for _, p := range []**topic{
		&t.theme, &t.settings, &t.account, &t.playback, &t.queue, &t.panel, &t.lyrics, &t.library,
		&t.downloads, &t.history, &t.search, &t.menu, &t.dialogs, &t.keyboard, &t.tools, &t.mcp,
		&t.art, &t.stats, &t.crash, &t.notice, &t.cache, &t.lastfm, &t.pull, &t.page,
	} {
		*p = newTopic()
		t.all = append(t.all, *p)
	}
	return t
}

// touch wakes whatever reads the topics. Call it after changing the plain
// fields a topic stands for, on the main thread (a.update, handlers).
func (a *app) touch(ts ...*topic) {
	for _, t := range ts {
		t.bump()
	}
}

// touchAll wakes every topic but the theme and the art: a coarse touch for
// code that cannot tell what it changed. It remakes most regions, so use a
// narrower touch where you can.
func (a *app) touchAll() {
	for _, t := range a.t.all {
		if t != a.t.theme && t != a.t.art {
			t.bump()
		}
	}
}

// derive is a memo of plain fields: fn reads them, the topics say when to
// read again, and what follows the memo runs only when its value changes.
// It is how a binding shows a plain field:
//
//	title := derive(func() string { return a.current.Title }, a.t.playback)
//	ui.Text(title)
//
// Make it in a view or a region (it lasts as long as that does), or once
// on the app.
func derive[T comparable](fn func() T, ts ...*topic) *ui.Memo[T] {
	return ui.NewMemo(func() T {
		for _, t := range ts {
			t.Get()
		}
		return fn()
	})
}

// deriveFunc is derive for values == cannot compare (slices, structs
// holding them): equal says whether two values are the same.
func deriveFunc[T any](fn func() T, equal func(a, b T) bool, ts ...*topic) *ui.Memo[T] {
	return ui.NewMemoFunc(func() T {
		for _, t := range ts {
			t.Get()
		}
		return fn()
	}, equal)
}

// regionKey is what a region follows: the key its owner gave, and a count
// that moves when the theme changes and what the region made took its colors
// once (see regionWith).
type regionKey[K comparable] struct {
	k    K
	bump uint64
}

// region makes build's elements, and makes them anew only when key changes
// (key is tracked, build is not: it runs as a view's body does, so read
// signals in it with Peek or bind them). Each area of the window is a region
// reading only what decides its structure; what changes inside it is bound.
// build runs with the m3 theme of the window given. A panic while building
// shows the crash dialog.
//
// The m3 elements follow the theme in place, glide included, so a theme
// change remakes nothing. Code that takes colors once with m3.Of() holds
// them from the moment it runs: a region that did so is made anew when the
// theme changes (to its target, once, with no glide), and one that did not
// is left as it is, with its focus, scroll and animations.
func region[K comparable](a *app, where string, key func() K, build func(K)) {
	regionWith(a, where, a.shownTheme(ui.Current()), a.th.Get, false, key, build)
}

// regionTheme is region for a window that has a theme of its own (the
// notch's), a memo's Get.
func regionTheme[K comparable](a *app, where string, theme func() *m3.Theme, key func() K, build func(K)) {
	regionWith(a, where, theme, theme, true, key, build)
}

// regionWith is region with the theme the elements follow (shown), the one
// that sets in the end (target), and whether the region gives the window its
// colors (the windows of the app do in openTheme).
func regionWith[K comparable](a *app, where string, shown, target func() *m3.Theme, own bool, key func() K, build func(K)) {
	bump := ui.NewSignal(uint64(0))
	ui.DynamicOn(func() regionKey[K] { return regionKey[K]{key(), bump.Get()} }, func(k regionKey[K]) {
		c := ui.Current()
		m3.ProvideLive(shown)
		if own {
			ui.Watch(shown, func(th, _ *m3.Theme) { c.SetTheme(th.UI(c.Theme())) })
		}
		before := m3.Baked()
		a.built("drawing "+where, func() { build(k.k) })
		if m3.Baked() != before {
			ui.Watch(target, func(th, prev *m3.Theme) {
				if prev != nil {
					bump.Set(bump.Peek() + 1)
				}
			})
		}
		// What a region inside took is its own, not this one's.
		m3.SetBaked(before)
	})
}

// built runs build, and turns a panic in it into the crash dialog.
func (a *app) built(where string, build func()) {
	defer func() {
		if v := recover(); v != nil {
			a.crashed(where, v, debug.Stack(), true)
		}
	}()
	build()
}

// scheme is the colors of the theme now, for a binding: it follows the
// theme, and its glide, of the window the binding runs in.
func (a *app) scheme() m3.Scheme { return a.shownTheme(currentWindow())().Scheme }

// currentWindow is the window whose view, handler or binding runs, nil where
// none does (a test's goroutine setting a signal).
func currentWindow() (c *ui.Context) {
	defer func() { _ = recover() }()
	return ui.Current()
}

// shownTheme is the theme the window c shows: the target, glided to.
func (a *app) shownTheme(c *ui.Context) func() *m3.Theme {
	if g := a.theme.glides[c]; g != nil {
		return g
	}
	if g := a.theme.glides[a.ctx]; g != nil {
		return g
	}
	return a.th.Get
}

// openTheme makes the theme memo of the app, if the view has none, and
// gives it, with its glide, to the window. Every window's view starts with it.
func (a *app) openTheme(c *ui.Context, fresh bool) {
	if a.th == nil || fresh {
		a.th = ui.NewMemo(func() *m3.Theme {
			a.t.settings.Get()
			a.t.theme.Get()
			return a.buildTheme(c.Theme().Dark)
		})
	}
	shown := a.glide()
	if a.theme.glides == nil {
		a.theme.glides = map[*ui.Context]func() *m3.Theme{}
	}
	a.theme.glides[c] = shown
	ui.OnCleanup(func() { delete(a.theme.glides, c) })
	m3.ProvideLive(shown)
	ui.Watch(shown, func(th, _ *m3.Theme) { c.SetTheme(th.UI(c.Theme())) })
	// The dynamic colour follows the artwork of what plays.
	ui.Watch(func() uint64 { return a.t.playback.Get() + a.t.art.Get() + a.t.settings.Get() }, func(_, _ uint64) {
		if a.followArtwork() {
			a.touch(a.t.theme)
		}
	})
}

// artLoaded is the thumbnail cache's callback, which runs on its workers:
// it wakes the art topic once per burst, on the main thread.
func (a *app) artLoaded() {
	if a.artPending.CompareAndSwap(false, true) {
		a.update(func() {
			a.artPending.Store(false)
			a.touch(a.t.art)
		})
	}
}

// bitmap is the thumbnail at url, nil until it has loaded: a memo that
// wakes only what shows that one picture, so bind it, don't read it in a
// region. url "" is a nil bitmap.
func (a *app) bitmap(url string, size int) *ui.Memo[*ui.Bitmap] {
	return ui.NewMemo(func() *ui.Bitmap {
		a.t.art.Get()
		if url == "" {
			return nil
		}
		return a.thumbs.Bitmap(url, size)
	})
}

// say shows msg as a toast (the old a.notice = msg). Set a.noticeHelp or
// a.noticePremium before it for the toasts with an action. a.notice keeps
// the last message.
func (a *app) say(msg string) {
	a.notice = msg
	a.noticeSeq++
	a.touch(a.t.notice)
}

// watched is what a.sync compares: the plain fields that decide the
// structure of a region, or that a bound value reads.
type watched struct {
	id, title, thumb, subtitle, playErr, playingID string
	byline                                         *youtube.TrackByline
	shuffle                                        bool
	repeat                                         repeatMode
	total                                          time.Duration
	muted                                          float64
	loudnessOK                                     bool
	isPlaying, isLoading                           bool

	queueLen, queueIndex int
	queueSource          string

	npOpen, npClosing, miniOpen, volumePopup bool
	npQueueOnly                              bool
	npTab                                    panelTab
	speedMenu                                string

	session                                          *session
	expired, signInErr                               string
	signInOpen                                       bool
	newPlaylist, deletePlaylist, addToPlaylist, tool any
	nerdOpen, privacyAsk                             bool
	crash                                            *crashState
	menuOpen                                         bool
	menuKey                                          string
	historyLen, historyRev                           int
	historyLoaded                                    bool
	blocked                                          uint64
	page                                             *pageData
	pageLoading                                      bool
	pageErr                                          string
}

func (a *app) watch() watched {
	w := watched{
		id: a.current.VideoID, title: a.current.Title, thumb: a.current.Thumbnail, subtitle: a.current.Subtitle, byline: a.current.Byline,
		playErr: a.playErr, playingID: a.playing.videoID, shuffle: a.shuffle, repeat: a.repeat,
		total: a.total, muted: a.muted, loudnessOK: a.loudnessOK,
		isPlaying: a.player.Playing(), isLoading: a.loading(),
		queueLen: a.queue.len(), queueIndex: a.queue.index, queueSource: a.queue.source,
		npOpen: a.nowPlaying.open, npClosing: a.nowPlaying.closing, miniOpen: a.nowPlaying.miniOpen,
		npQueueOnly: a.nowPlaying.queueOnly, volumePopup: a.nowPlaying.volumePopup, npTab: a.nowPlaying.tab, speedMenu: a.nowPlaying.speedMenu,
		session: a.account.session, expired: a.account.expired, signInErr: a.account.signIn.err, signInOpen: a.account.signIn.open,
		nerdOpen: a.nerd != nil && a.nerd.open, privacyAsk: a.privacy.ask,
		crash: a.crash, menuOpen: a.menu.open, menuKey: a.menu.key,
		historyLen: len(a.history), historyRev: a.historyRev, historyLoaded: a.historyLoaded,
		blocked: a.blockedVersion,
		page:    a.page, pageLoading: a.page.feed.loading, pageErr: a.page.feed.err,
	}
	if a.newPlaylist != nil {
		w.newPlaylist = a.newPlaylist
	}
	if a.deletePlaylist != nil {
		w.deletePlaylist = a.deletePlaylist
	}
	if a.addToPlaylist != nil {
		w.addToPlaylist = a.addToPlaylist
	}
	if a.toolHelp != nil {
		w.tool = a.toolHelp
	}
	return w
}

// sync is the bridge from the plain fields to the signals. It runs after
// every a.update and every handler wrapped in a.on, compares what it saw
// last with the fields now, and touches the topics of the groups that
// changed. It also keeps the position and volume signals in step with
// a.scrub and a.volume. A field it does not watch needs an explicit
// a.touch.
func (a *app) sync() {
	now, was := a.watch(), a.seen
	a.seen = now
	if now != was {
		if now.id != was.id || now.title != was.title || now.thumb != was.thumb || now.subtitle != was.subtitle || now.byline != was.byline ||
			now.playErr != was.playErr || now.playingID != was.playingID || now.shuffle != was.shuffle ||
			now.repeat != was.repeat || now.total != was.total || now.muted != was.muted || now.loudnessOK != was.loudnessOK ||
			now.isPlaying != was.isPlaying || now.isLoading != was.isLoading {
			a.touch(a.t.playback)
		}
		if now.queueLen != was.queueLen || now.queueIndex != was.queueIndex || now.queueSource != was.queueSource {
			a.touch(a.t.queue)
		}
		if now.npOpen != was.npOpen || now.npClosing != was.npClosing || now.miniOpen != was.miniOpen ||
			now.volumePopup != was.volumePopup || now.npQueueOnly != was.npQueueOnly || now.npTab != was.npTab || now.speedMenu != was.speedMenu {
			a.touch(a.t.panel)
		}
		if now.session != was.session || now.expired != was.expired || now.signInErr != was.signInErr || now.signInOpen != was.signInOpen {
			a.touch(a.t.account)
		}
		if now.newPlaylist != was.newPlaylist || now.deletePlaylist != was.deletePlaylist || now.addToPlaylist != was.addToPlaylist ||
			now.tool != was.tool || now.nerdOpen != was.nerdOpen || now.privacyAsk != was.privacyAsk {
			a.touch(a.t.dialogs)
		}
		if now.crash != was.crash {
			a.touch(a.t.crash)
		}
		if now.menuOpen != was.menuOpen || now.menuKey != was.menuKey {
			a.touch(a.t.menu)
		}
		if now.historyLen != was.historyLen || now.historyRev != was.historyRev || now.historyLoaded != was.historyLoaded {
			a.touch(a.t.history)
		}
		if now.blocked != was.blocked {
			a.touch(a.t.library)
		}
	}
	if a.page.rowsDirty || now.page != was.page || now.pageLoading != was.pageLoading || now.pageErr != was.pageErr {
		a.touch(a.t.page)
	}
	if !a.scrubbing {
		a.pos.Set(a.scrub)
	}
	a.vol.Set(a.volume)
}
