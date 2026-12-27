package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"pgregory.net/rapid"

	"github.com/elianiva/meiro/youtube"
)

type switchable struct {
	mode string
	asks int
}

func (s *switchable) RoundTrip(request *http.Request) (*http.Response, error) {
	s.asks++
	switch s.mode {
	case "offline":
		return nil, errors.New("dial tcp: lookup music.youtube.com: no such host")
	case "server":
		return &http.Response{StatusCode: http.StatusInternalServerError, Status: "500 Internal Server Error", Header: make(http.Header), Body: io.NopCloser(strings.NewReader("boom")), Request: request}, nil
	case "empty":
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: request}, nil
	}
	return fakeMusic{}.RoundTrip(request)
}

func stateApp(t *testing.T, s *switchable, signedIn bool) *app {
	a := newTestApp(t)
	make := func(auth *youtube.CookieAuth) *youtube.Client {
		return youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: s}, CookieAuth: auth})
	}
	a.account.newClient, a.account.public = make, make(nil)
	if signedIn {
		signIn(t, a)
	}
	return a
}

func open(t testing.TB, a *app, path string) *ui.Tester {
	a.router.Push(path)
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	return tt
}

func mustShow(t rapid.TB, tt *ui.Tester, texts ...string) {
	for _, text := range texts {
		if !tt.HasText(text) {
			t.Errorf("missing %q in %q", text, tt.Texts())
		}
	}
}

func mustNotShow(t rapid.TB, tt *ui.Tester, texts ...string) {
	for _, text := range texts {
		if tt.HasText(text) {
			t.Errorf("unexpected %q in %q", text, tt.Texts())
		}
	}
}

var pageStatePaths = []string{"/home", "/explore", "/library", "/album/MPREb_test", "/playlist/VLPL_video", "/artist/UCartist", "/search"}

var pageStateHealthy = map[string]string{"/home": "Quick picks", "/explore": "Moods", "/library": "Liked Music", "/album/MPREb_test": "Album Track One", "/playlist/VLPL_video": "Playlist video", "/artist/UCartist": "Artist Track", "/search": "Yorushika"}

var pageStateEmpty = map[string]string{"/home": "Nothing to show yet", "/explore": "Nothing to explore yet", "/library": "Your library is empty", "/album/MPREb_test": "This album is empty", "/playlist/VLPL_video": "This playlist is empty", "/artist/UCartist": "Nothing here yet", "/search": "No results for “yorushika”"}

func TestPageStatesShowTheirMessageAndRetry(tb *testing.T) {
	rapid.Check(tb, func(t *rapid.T) {
		path := rapid.SampledFrom(pageStatePaths).Draw(t, "path")
		mode := rapid.SampledFrom([]string{"offline", "server", "empty", ""}).Draw(t, "mode")
		s := &switchable{mode: mode}
		a := stateApp(tb, s, path == "/library")
		var tt *ui.Tester
		if path == "/search" {
			tt = newTester(tb, a.view, 1000, 700)
			a.router.Push("/search")
			tt.Frame()
			if err := tt.Click(searchPlaceholder); err != nil {
				t.Fatal(err)
			}
			tt.Type("yorushika")
			tt.Key(0, ui.KeyEnter)
			answerSearch(tb, a, tt)
		} else {
			tt = open(tb, a, path)
		}
		healthy, empty := pageStateHealthy[path], pageStateEmpty[path]
		switch mode {
		case "offline":
			mustShow(t, tt, "You are offline", "Check your connection, then retry.", "Retry")
			mustNotShow(t, tt, "Could not load this page", healthy)
		case "server":
			mustShow(t, tt, "Could not load this page", "HTTP 500", "Retry")
			mustNotShow(t, tt, "You are offline", healthy)
		case "empty":
			mustShow(t, tt, empty, "Retry")
			mustNotShow(t, tt, "You are offline", "Could not load this page", healthy)
		default:
			mustShow(t, tt, healthy)
			mustNotShow(t, tt, "Retry", "You are offline", "Could not load this page")
			return
		}
		asked := s.asks
		if err := tt.Click("Retry"); err != nil {
			t.Fatal(err)
		}
		if path == "/search" {
			answerSearch(tb, a, tt)
		}
		if s.asks == asked {
			t.Fatal("Retry asked nothing")
		}
		mustShow(t, tt, "Retry")
		s.mode = ""
		if err := tt.Click("Retry"); err != nil {
			t.Fatal(err)
		}
		if path == "/search" {
			answerSearch(tb, a, tt)
		}
		mustShow(t, tt, healthy)
		mustNotShow(t, tt, "Retry", "You are offline", "Could not load this page", empty)
	})
}

func TestStaleErrorDoesNotReachAnotherPage(tb *testing.T) {
	rapid.Check(tb, func(t *rapid.T) {
		first, second := "/home", "/explore"
		if rapid.Bool().Draw(t, "swap") {
			first, second = second, first
		}
		s := &switchable{mode: "offline"}
		a := stateApp(tb, s, false)
		var held []func()
		a.run = func(work func()) { held = append(held, work) }
		tt := open(tb, a, first)
		a.run = func(work func()) { work() }
		s.mode = ""
		a.router.Push(second)
		tt.Frame()
		s.mode = "offline"
		for _, work := range held {
			work()
		}
		tt.Frame()
		mustShow(t, tt, pageStateHealthy[second])
		mustNotShow(t, tt, "You are offline", "Retry", pageStateHealthy[first])
	})
}

// shortLibrary answers the first page of the library and refuses the rest.
type shortLibrary struct{ status int }

func (s shortLibrary) RoundTrip(request *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(request.Body)
	status, reply := s.status, "refused"
	switch asked := string(body); {
	case strings.Contains(asked, "FEmusic_library_landing"):
		status, reply = http.StatusOK, strings.TrimSuffix(libraryPage(), "}")+`,"continuations":[{"nextContinuationData":{"continuation":"library-more"}}]}`
	case !strings.Contains(asked, "library-more"):
		request.Body = io.NopCloser(strings.NewReader(asked))
		return fakeMusic{}.RoundTrip(request)
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: make(http.Header), Body: io.NopCloser(strings.NewReader(reply)), Request: request}, nil
}

func TestTheLibraryKeepsThePagesThatLoaded(tb *testing.T) {
	rapid.Check(tb, func(t *rapid.T) {
		status := rapid.SampledFrom([]int{http.StatusBadRequest, http.StatusNotFound, http.StatusInternalServerError}).Draw(t, "status")
		a := signedInApp(tb)
		auth, _ := youtube.NewCookieAuth("SAPISID=test", youtube.CookieOptions{})
		client := youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: shortLibrary{status}}, CookieAuth: auth})
		a.account.session.Set(&session{client: client})
		tt := open(tb, a, "/library")
		mustShow(t, tt, "Liked Music", "Could not load your whole library")
		mustNotShow(t, tt, "Could not load this page", "Your library is empty")
		if a.page.Peek().fresh(time.Now()) || a.knownPlaylists.client == client {
			t.Fatal("a short library was kept as the whole one")
		}
	})
}

// partedLibrary is a library of shelves that each come in pages of a few items.
// It calls before ahead of every page after the first, one at a time.
type partedLibrary struct {
	shelves [][]int // the items of each page of each shelf
	songs   []bool  // whether a shelf starts with timed songs
	mu      *sync.Mutex
	before  func()
	fails   func() bool
}

func (m partedLibrary) RoundTrip(request *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(request.Body)
	asked := string(body)
	answer := func(reply string) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(reply)), Request: request}, nil
	}
	page := func(shelf, page int) string {
		var items []string
		for i := range m.shelves[shelf][page] {
			title := fmt.Sprintf("Card %d-%d-%d", shelf, page, i)
			if m.songs[shelf] && page == 0 {
				items = append(items, fmt.Sprintf(`{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":%q},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":%q}]}}},{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Someone"},{"text":" • "},{"text":"3:00"}]}}}]}}`, title, title))
				continue
			}
			items = append(items, fmt.Sprintf(`{"musicTwoRowItemRenderer":{"title":{"runs":[{"text":%q}]},"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}}}`, title, "VLPL"+strings.ReplaceAll(title, " ", "")))
		}
		next := ""
		if page+1 < len(m.shelves[shelf]) {
			next = fmt.Sprintf(`,"continuations":[{"nextContinuationData":{"continuation":"parted-%d-%d"}}]`, shelf, page+1)
		}
		return `{"items":[` + strings.Join(items, ",") + `]` + next + `}`
	}
	if strings.Contains(asked, "FEmusic_library_landing") {
		var shelves []string
		for i := range m.shelves {
			shelves = append(shelves, `{"gridRenderer":`+page(i, 0)+`}`)
		}
		return answer(`{"contents":{"sectionListRenderer":{"contents":[` + strings.Join(shelves, ",") + `]}}}`)
	}
	_, rest, ok := strings.Cut(asked, `"continuation":"parted-`)
	if !ok {
		request.Body = io.NopCloser(strings.NewReader(asked))
		return fakeMusic{}.RoundTrip(request)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.before()
	if m.fails() {
		return nil, errors.New("connection reset by peer")
	}
	var shelf, number int
	_, _ = fmt.Sscanf(rest, "%d-%d", &shelf, &number)
	return answer(`{"continuationContents":{"gridContinuation":` + page(shelf, number) + `}}`)
}

func drawPartedLibrary(t *rapid.T) partedLibrary {
	m := partedLibrary{mu: new(sync.Mutex), before: func() {}, fails: func() bool { return false }}
	m.shelves = rapid.SliceOfN(rapid.SliceOfN(rapid.IntRange(1, 9), 1, 5), 1, 3).Draw(t, "shelves")
	m.songs = rapid.SliceOfN(rapid.Bool(), len(m.shelves), len(m.shelves)).Draw(t, "starts with songs")
	m.songs[0] = m.songs[0] && rapid.Bool().Draw(t, "the first too")
	return m
}

// libraryCards is every item of the library page, in order, with how it shows.
func libraryCards(a *app) []string {
	var out []string
	for _, r := range a.page.Peek().rows {
		for _, item := range r.items {
			out = append(out, fmt.Sprintf("%d %s", r.kind, item.Title))
		}
	}
	return out
}

// The library grows only at its end as its pages arrive, so what shows stays
// where it is, and a card that shows is not made anew, which would load its
// artwork again: it keeps the focus.
func TestTheLibraryGrowsAtItsEnd(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		m := drawPartedLibrary(t)
		pages := 0
		for _, shelf := range m.shelves {
			pages += len(shelf) - 1
		}
		failAt, asked := rapid.IntRange(0, 2*pages+1).Draw(t, "the page that fails"), 0
		m.fails = func() bool { asked++; return asked == failAt }
		var a *app
		var tt *ui.Tester
		var seen []string
		focused := ""
		var at ui.Rect
		look := func() {
			tt.Frame()
			now := libraryCards(a)
			r.must(len(now) >= len(seen) && slices.Equal(now[:len(seen)], seen), "the library went from %q to %q", seen, now)
			seen = now
			if focused != "" {
				place, _ := tt.Find(focused)
				r.must(tt.Focused(focused) && place == at, "%s was made anew or moved from %v to %v", focused, at, place)
			} else if len(now) > 1 {
				_, focused, _ = strings.Cut(rapid.SampledFrom(now[1:]).Draw(t, "focused"), " ")
				if tt.Focus(focused) != nil {
					focused = "" // out of view
				} else {
					tt.Frame()
					at, _ = tt.Find(focused)
				}
			}
		}
		m.before = func() {
			look()
			r.must(len(seen) > 1 || m.songs[0], "nothing shows while the library loads: %q", tt.Texts())
		}
		a = changingApp(r, &m)
		var load func()
		a.run = func(work func()) { load = work }
		tt = open(r, a, "/library")
		load()
		look()

		short := failAt > 0 && failAt <= pages
		r.must(tt.HasText(shortLibraryNotice) == short && a.page.Peek().loaded() != short, "failed at %d of %d: %q", failAt, pages, tt.Texts())
		if short {
			return
		}
		want := []string{newPlaylistItem.Title}
		for shelf, pages := range m.shelves {
			for page, n := range pages {
				for i := range n {
					want = append(want, fmt.Sprintf("Card %d-%d-%d", shelf, page, i))
				}
			}
		}
		var got []string
		for _, card := range seen {
			_, title, _ := strings.Cut(card, " ")
			got = append(got, title)
		}
		// New playlist leads the first shelf of cards.
		slices.Sort(want)
		slices.Sort(got)
		r.must(slices.Equal(got, want), "the library has %q, want %q", got, want)
		r.must(len(a.knownPlaylists.items) == len(want)-1-songsIn(m), "%d playlists known of %q", len(a.knownPlaylists.items), got)
	})
}

func songsIn(m partedLibrary) int {
	n := 0
	for i, songs := range m.songs {
		if songs {
			n += m.shelves[i][0]
		}
	}
	return n
}

// Going back to a library left while it loaded shows the part it had, and the
// whole of it once that is there.
func TestALibraryLeftWhileItLoads(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		m := drawPartedLibrary(t)
		m.shelves[0], m.songs[0] = append(m.shelves[0], 3), false
		var a *app
		var tt *ui.Tester
		var held []func()
		leave := rapid.IntRange(1, len(m.shelves[0])-1).Draw(t, "pages before leaving")
		asked := 0
		m.before = func() {
			if asked++; asked == leave {
				tt.Frame()
				a.router.Push("/explore")
				tt.Frame()
			}
		}
		broken := false
		m.fails = func() bool { return broken }
		a = changingApp(r, &m)
		a.run = func(work func()) { held = append(held, work) }
		step := func() {
			work := held[0]
			held = held[1:]
			work()
			tt.Frame()
		}
		tt = open(r, a, "/library")
		left := a.page.Peek()
		step()
		part := left.size()
		r.must(a.page.Peek() != left && part > 0 && left.feed.partial, "the page left has %d items", part)
		for len(held) > 0 {
			step()
		}
		r.must(left.size() == part, "a page left went on from %d to %d items", part, left.size())
		a.router.Back()
		tt.Frame()
		r.must(a.page.Peek() == left && len(libraryCards(a)) == part+1, "going back shows %q", tt.Texts())
		broken = rapid.Bool().Draw(t, "broken")
		step()
		total := 0
		for _, shelf := range m.shelves {
			for _, n := range shelf {
				total += n
			}
		}
		if broken {
			total = part
		}
		r.must(left.size() == total && left.loaded() == !broken && tt.HasText(shortLibraryNotice) == broken, "the library has %d items, want %d: %q", left.size(), total, tt.Texts())
		r.must(!slices.ContainsFunc(left.rows, func(r row) bool { return r.kind == rowStreaming }), "the loading row stays")
	})
}

// changingPlaylist is a playlist that YouTube may change or stop sending, and
// counts what is read.
type changingPlaylist struct {
	integrationsPlaylistMusic
	err    error
	answer func() error // decides whether a read fails, if set
	reads  int
}

func (m *changingPlaylist) RoundTrip(request *http.Request) (*http.Response, error) {
	if strings.HasSuffix(request.URL.Path, "/browse") {
		if m.reads++; m.err != nil {
			return nil, m.err
		}
		if m.answer != nil {
			if err := m.answer(); err != nil {
				return nil, err
			}
		}
	}
	return m.integrationsPlaylistMusic.RoundTrip(request)
}

func rapidTracks(name string, n int) []youtube.MusicItem {
	out := make([]youtube.MusicItem, n)
	for i := range out {
		out[i] = youtube.MusicItem{VideoID: name + strconv.Itoa(i), Title: fmt.Sprintf("%s song %d", name, i), Subtitle: "Someone", Duration: "3:00"}
	}
	return out
}

func changingApp(t testing.TB, music http.RoundTripper) *app {
	resetFakes()
	t.Cleanup(resetFakes)
	a := newTestApp(t)
	a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
		return youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: music}, CookieAuth: auth})
	}
	signIn(t, a)
	return a
}

// Neither a rating given meanwhile nor pages too large to keep make going back
// read a playlist again, and its songs have the rating. The library, which
// depends on ratings, is read again.
func TestGoingBackReadsNoPlaylistAgain(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		n := rapid.IntRange(2, 12).Draw(t, "songs")
		m := &changingPlaylist{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks("one", n), pageSize: rapid.IntRange(1, 12).Draw(t, "page size")}}
		a := changingApp(r, m)
		tt := open(r, a, "/library")
		var late func()
		if rapid.Bool().Draw(t, "later songs land after the rating") {
			a.run = func(work func()) {
				if a.pageSimilar.busy() && late == nil {
					late = work
					return
				}
				work()
			}
		}
		a.router.Push("/playlist/VLPL_rapid")
		tt.Frame()
		huge := rapid.Bool().Draw(t, "huge")
		if huge {
			a.page.Peek().feed.similar = make([]youtube.MusicItem, pageCacheSongs)
		}
		a.router.Push("/explore")
		tt.Frame()
		want := make([]youtube.LikeStatus, n)
		rated := rapid.IntRange(-1, n-1).Draw(t, "rated")
		if rated >= 0 {
			rating := rapid.SampledFrom([]youtube.LikeStatus{youtube.Liked, youtube.Disliked}).Draw(t, "rating")
			refuseWrites.Store(rapid.Bool().Draw(t, "refused"))
			if !refuseWrites.Load() {
				want[rated] = rating
			}
			a.toggleRating(m.tracks[rated], rating)
		}
		if late != nil {
			late()
		}
		reads := m.reads
		a.router.Back()
		tt.Frame()
		var got []youtube.LikeStatus
		for _, item := range a.page.Peek().playable {
			got = append(got, item.Like)
		}
		r.must(m.reads == reads && slices.Equal(ids(a.page.Peek().playable), ids(m.tracks)), "going back read %d pages and shows %v", m.reads-reads, ids(a.page.Peek().playable))
		r.must(slices.Equal(got, want), "ratings %v, want %v", got, want)
		a.router.Back()
		tt.Frame()
		r.must((m.reads > reads) == (rated >= 0 || huge), "the library was read %d times after rating song %d", m.reads-reads, rated)
	})
}

// A page left long ago shows at once, and is replaced only by a whole new page
// that still belongs there.
func TestAnOldPageShowsWhileItLoadsAgain(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		m := &changingPlaylist{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks("one", rapid.IntRange(30, 60).Draw(t, "songs")), pageSize: rapid.IntRange(10, 60).Draw(t, "page size")}}
		a := changingApp(r, m)
		tt := open(r, a, "/playlist/VLPL_rapid")
		u := integrationUI{r, tt}
		before, p := m.tracks, a.page.Peek()
		shows := func(tracks []youtube.MusicItem) bool { return slices.Equal(ids(a.page.Peek().playable), ids(tracks)) }
		tt.Scroll(ui.Point{X: 500, Y: 500}, 0, float32(rapid.IntRange(1, 1000).Draw(t, "scrolled")))
		tt.Frame()
		place := p.scroll.Y()
		a.router.Push("/explore")
		tt.Frame()
		p.loadedAt = p.loadedAt.Add(-pageCacheTTL)

		m.tracks = append(slices.Clone(before), rapidTracks("two", rapid.IntRange(1, 5).Draw(t, "new songs"))...)
		var held []func()
		a.run = func(work func()) { held = append(held, work) }
		step := func() {
			work := held[0]
			held = held[1:]
			work()
			tt.Frame()
		}
		a.router.Back()
		tt.Frame()
		r.must(len(held) == 1 && shows(before) && p.scroll.Y() == place, "going back shows %q at %v, want the old songs at %v", tt.Texts(), p.scroll.Y(), place)

		switch rapid.SampledFrom([]string{"answered", "filtered", "failed", "left", "signed out", "rated"}).Draw(t, "then") {
		case "answered":
			step()
			r.must(shows(m.tracks) && p.scroll.Y() == place, "the new page has %d songs at %v, want %d at %v", len(p.playable), p.scroll.Y(), len(m.tracks), place)
		case "filtered":
			p.scroll.ScrollTo(0, 0)
			tt.Frame()
			u.click("Search in this playlist")
			tt.Frame()
			tt.Type("two song")
			u.frames(2)
			step()
			u.frames(2)
			r.must(a.detailFilter == "two song" && shows(m.tracks) && tt.HasText("two song 0") && !tt.HasText("one song 0"), "the filter %q shows %q", a.detailFilter, tt.Texts())
		case "failed":
			m.err = errors.New("connection reset by peer")
			step()
			mustNotShow(r, tt, "Retry", "You are offline")
			r.must(shows(before) && p.scroll.Y() == place, "a failed refresh left %q at %v", tt.Texts(), p.scroll.Y())
			m.err = nil
			a.router.Push("/settings")
			tt.Frame()
			held = nil
			a.router.Back()
			tt.Frame()
			step()
			r.must(shows(m.tracks), "the next visit did not try again: %q", tt.Texts())
		case "left":
			a.router.Push("/explore")
			tt.Frame()
			for len(held) > 0 {
				step()
			}
			mustShow(r, tt, "Moods")
			r.must(slices.Equal(ids(p.playable), ids(before)), "an answer to a page left changed it to %v", ids(p.playable))
		case "signed out":
			public := &changingPlaylist{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks("public", 3), pageSize: 3}}
			a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: public}})
			a.endSession("")
			tt.Frame()
			r.must(len(a.page.Peek().playable) == 0, "signing out left the account's songs: %q", tt.Texts())
			for len(held) > 0 {
				step()
			}
			r.must(shows(public.tracks), "signed out, the page shows %v", ids(a.page.Peek().playable))
		case "rated":
			refuseWrites.Store(rapid.Bool().Draw(t, "refused"))
			a.toggleLike(before[0])
			step() // the refresh asked for before the rating
			r.must(shows(before) && p.playable[0].Like == youtube.Liked, "an answer from before the rating replaced it: %v", p.playable[0].Like)
			step() // the rating
			r.must((p.playable[0].Like == youtube.Liked) != refuseWrites.Load() && len(held) == 1, "the rating is %v with %d requests held", p.playable[0].Like, len(held))
			step() // the refresh asked for after it
			r.must(shows(m.tracks), "the page was not loaded again after the rating")
		}
	})
}

// heldPlaylist opens the playlist of m and holds what runs in the background
// from the second page on. step runs the oldest of it.
func heldPlaylist(r *rootUIRapidTB, m *changingPlaylist) (a *app, tt *ui.Tester, step func() bool) {
	resetFakes()
	a, _ = playbackApp(r)
	a.downloads.dir = r.TempDir()
	a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
		return youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: m}, CookieAuth: auth})
	}
	signIn(r, a)
	var held []func()
	a.run = func(work func()) {
		if a.pageSimilar.busy() || a.queueRest.busy() || len(a.writing) > 0 {
			held = append(held, work)
			return
		}
		work()
	}
	tt = open(r, a, "/playlist/VLPL_rapid")
	return a, tt, func() bool {
		if len(held) == 0 {
			return false
		}
		work := held[0]
		held = held[1:]
		work()
		tt.Frame()
		return true
	}
}

func pagesOf(songs, size int) int { return (songs + size - 1) / size }

// The songs of a playlist come at its end as its pages do. Whatever the
// listener does meanwhile, each page is read once, and nothing takes the songs
// that are there for all of them.
func TestAPlaylistGrowsAsItsPagesArrive(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		n, size := rapid.IntRange(20, 90).Draw(t, "songs"), rapid.IntRange(4, 30).Draw(t, "page size")
		m := &changingPlaylist{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks("one", n), pageSize: size}}
		reads := pagesOf(n, size)
		if rapid.Bool().Draw(t, "suggestions") {
			m.suggestions = rapidTracks("pick", 3)
			reads++
		}
		a, tt, step := heldPlaylist(r, m)
		tt.Scroll(ui.Point{X: 500, Y: 500}, 0, float32(rapid.IntRange(0, 300).Draw(t, "scrolled")))
		tt.Frame()
		page := a.page.Peek()
		place := page.scroll.Y()
		want := make([]youtube.LikeStatus, n)
		has := 0
		for more := true; more; more = step() {
			if a.page.Peek() == page {
				got := ids(page.playable)
				if a.detailSort.ordered() && len(got) < n {
					r.must(len(got) == has, "a sorted playlist went from %d to %d songs", has, len(got))
					slices.SortFunc(got, func(x, y string) int { return slices.Index(ids(m.tracks), x) - slices.Index(ids(m.tracks), y) })
				}
				r.must(len(got) >= has && (a.detailSort.ordered() || slices.Equal(got, ids(m.tracks[:len(got)]))), "after %d songs the playlist has %v", has, got)
				r.must(page.scroll.Y() == place, "the page moved from %v to %v", place, page.scroll.Y())
				download, _, _ := a.pageDownload()
				r.must(download.disabled || len(got) == n, "Download takes %d of %d songs", len(got), n)
				has = len(got)
			}
			switch rapid.SampledFrom([]string{"wait", "wait", "rate", "leave", "return", "sort"}).Draw(t, "then") {
			case "rate":
				song := rapid.IntRange(0, n-1).Draw(t, "rated")
				if want[song] == youtube.LikeUnknown {
					want[song] = youtube.Liked
					a.toggleLike(m.tracks[song])
				}
			case "leave":
				if a.page.Peek() == page {
					a.router.Push("/settings")
				}
			case "return":
				if a.page.Peek() != page {
					a.router.Back()
				}
			case "sort":
				if a.page.Peek() == page {
					a.detailSort.desc = !a.detailSort.desc
					page.touch()
				}
			}
			tt.Frame()
		}
		if a.page.Peek() != page {
			a.router.Back()
		}
		a.detailSort = playlistSort{}
		page.touch()
		tt.Frame()
		var likes []youtube.LikeStatus
		for _, item := range page.playable {
			likes = append(likes, item.Like)
		}
		r.must(a.page.Peek() == page && slices.Equal(ids(page.playable), ids(m.tracks)) && slices.Equal(likes, want), "the playlist ends with %v rated %v, want %v", ids(page.playable), likes, want)
		r.must(m.reads == reads && len(page.feed.similar) == len(m.suggestions), "%d reads, want %d, and %d suggestions", m.reads, reads, len(page.feed.similar))
		r.must(!slices.ContainsFunc(page.rows, func(r row) bool { return r.kind == rowStreaming }), "the loading row stays")
	})
}

// Playing a playlist that still loads plays all of it.
func TestPlayingAPlaylistWhileItsPagesArrive(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		n, size := rapid.IntRange(20, 60).Draw(t, "songs"), rapid.IntRange(4, 20).Draw(t, "page size")
		m := &changingPlaylist{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks("one", n), pageSize: size}}
		a, tt, step := heldPlaylist(r, m)
		for range rapid.IntRange(0, pagesOf(n, size)).Draw(t, "pages") {
			step()
		}
		a.detailSort.desc = rapid.Bool().Draw(t, "sorted")
		a.page.Peek().touch()
		for range rapid.IntRange(0, 2).Draw(t, "pages after the sort") {
			step()
		}
		button := rapid.SampledFrom([]string{"Play", "Shuffle"}).Draw(t, "button")
		r.must(tt.Click(button) == nil, "no %s: %q", button, tt.Texts())
		for step() {
		}
		got, want := ids(a.queue.items()), ids(m.tracks)
		if button == "Shuffle" || a.detailSort.desc {
			slices.Sort(got)
			slices.Sort(want)
		}
		r.must(slices.Equal(got, want), "%s queued %v", button, got)
	})
}

// A page that fails is asked for again. If it keeps failing the songs before it
// stay, and Try again goes on from there.
func TestAPlaylistKeepsThePagesThatArrived(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		n, size := rapid.IntRange(20, 60).Draw(t, "songs"), rapid.IntRange(4, 15).Draw(t, "page size")
		m := &changingPlaylist{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks("one", n), pageSize: size}}
		a, tt, step := heldPlaylist(r, m)
		page := a.page.Peek()
		good := rapid.IntRange(0, pagesOf(n, size)-2).Draw(t, "pages before the failure")
		for range good {
			step()
		}
		reads, fails := m.reads, rapid.IntRange(1, restTries+1).Draw(t, "failures")
		m.answer = func() error {
			if m.reads-reads <= fails {
				return errors.New("connection reset by peer")
			}
			return nil
		}
		for step() {
		}
		if fails < restTries {
			r.must(slices.Equal(ids(page.playable), ids(m.tracks)) && a.notice == "", "after %d failures the playlist has %v and says %q", fails, ids(page.playable), a.notice)
			return
		}
		has := size * (good + 1)
		download, _, _ := a.pageDownload()
		r.must(slices.Equal(ids(page.playable), ids(m.tracks[:has])) && download.disabled && a.notice != "", "the playlist kept %v and says %q", ids(page.playable), a.notice)
		r.must(page.rows[len(page.rows)-1].kind == rowMore, "the playlist ends in %+v", page.rows[len(page.rows)-1])
		m.answer = nil
		if rapid.Bool().Draw(t, "leave") {
			a.router.Push("/settings")
			tt.Frame()
			a.router.Back()
		} else {
			page.scroll.ScrollTo(0, page.scroll.MaxY())
			tt.Frame()
			r.must(tt.Click(page.rows[len(page.rows)-1].title) == nil, "no way to go on: %q", tt.Texts())
		}
		tt.Frame()
		for step() {
		}
		r.must(slices.Equal(ids(page.playable), ids(m.tracks)), "going on left %v", ids(page.playable))
	})
}

// twoPlaylists answers for VLPL_second as well, with songs of its own.
type twoPlaylists struct{ first, second *changingPlaylist }

func (m twoPlaylists) RoundTrip(request *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(request.Body)
	asked := string(body)
	if !strings.Contains(asked, "VLPL_second") && !strings.Contains(asked, `"second-`) {
		request.Body = io.NopCloser(strings.NewReader(asked))
		return m.first.RoundTrip(request)
	}
	request.Body = io.NopCloser(strings.NewReader(strings.NewReplacer("VLPL_second", "VLPL_rapid", `"second-`, `"rapid-`).Replace(asked)))
	response, err := m.second.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	reply, _ := io.ReadAll(response.Body)
	response.Body = io.NopCloser(strings.NewReader(strings.ReplaceAll(string(reply), `"rapid-`, `"second-`)))
	return response, nil
}

// A playlist opened while another loads gets all its songs, and going back to
// the first one shows what it had and goes on. Signing out ends both.
func TestASecondPlaylistLoadsWhileTheFirstWaits(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		playlist := func(name string) *changingPlaylist {
			return &changingPlaylist{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks(name, rapid.IntRange(20, 60).Draw(t, name)), pageSize: rapid.IntRange(4, 15).Draw(t, name+" page size")}}
		}
		one, two := playlist("one"), playlist("two")
		a, tt, step := heldPlaylist(r, one)
		a.account.session.Set(&session{client: youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: twoPlaylists{one, two}}})})
		a.reloadPage()
		tt.Frame()
		first := a.page.Peek()
		for first.size() == 0 {
			step()
		}
		one.reads = 1
		for range rapid.IntRange(0, 2).Draw(t, "pages of the first") {
			step()
		}
		a.router.Push("/playlist/VLPL_second")
		tt.Frame()
		had := first.size()
		for range rapid.IntRange(0, 8).Draw(t, "pages of the second") {
			step()
		}
		second := a.page.Peek()
		if rapid.Bool().Draw(t, "all of the second") {
			for step() {
			}
			r.must(slices.Equal(ids(second.playable), ids(two.tracks)), "opened while another loads, the playlist ends with %v", ids(second.playable))
		}

		if rapid.Bool().Draw(t, "sign out") {
			public := &changingPlaylist{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks("public", 30), pageSize: 10}}
			a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: twoPlaylists{public, public}}})
			reads := one.reads + two.reads
			a.endSession("")
			tt.Frame()
			for step() {
			}
			// Each playlist had at most one page on its way.
			r.must(one.reads+two.reads <= reads+2, "signed out, %d more pages of the account were read", one.reads+two.reads-reads)
			r.must(slices.Equal(ids(a.page.Peek().playable), ids(public.tracks)), "signed out, the page shows %v", ids(a.page.Peek().playable))
			return
		}

		old := rapid.Bool().Draw(t, "old")
		if old {
			first.loadedAt = first.loadedAt.Add(-pageCacheTTL)
		}
		a.router.Back()
		tt.Frame()
		r.must(a.page.Peek() == first && len(first.playable) >= had, "going back shows %d songs of %d", len(first.playable), had)
		for step() {
		}
		r.must(slices.Equal(ids(first.playable), ids(one.tracks)), "the first playlist ends with %v", ids(first.playable))
		// What was on its way as a playlist stopped is asked for again.
		r.must(old || one.reads <= pagesOf(len(one.tracks), one.pageSize)+1, "the first playlist took %d reads", one.reads)
		a.router.Push("/playlist/VLPL_second")
		tt.Frame()
		for step() {
		}
		r.must(slices.Equal(ids(a.page.Peek().playable), ids(two.tracks)), "the second playlist ends with %v", ids(second.playable))
	})
}

// longHome is a home feed of one shelf a page.
type longHome struct{ pages int }

func (m longHome) RoundTrip(request *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(request.Body)
	page := 0
	if _, rest, ok := strings.Cut(string(body), `"continuation":"home-`); ok {
		number, _, _ := strings.Cut(rest, `"`)
		page, _ = strconv.Atoi(number)
	} else if !strings.Contains(string(body), "FEmusic_home") {
		request.Body = io.NopCloser(strings.NewReader(string(body)))
		return fakeMusic{}.RoundTrip(request)
	}
	next, title := "", "Quick picks"
	if page+1 < m.pages {
		next = fmt.Sprintf(`,"continuations":[{"nextContinuationData":{"continuation":"home-%d"}}]`, page+1)
	}
	if page > 0 {
		title = fmt.Sprintf("Shelf %d", page)
	}
	reply := fmt.Sprintf(`{"contents":{"sectionListRenderer":{"contents":[{"musicCarouselShelfRenderer":{
		"header":{"musicCarouselShelfBasicHeaderRenderer":{"title":{"runs":[{"text":%q}]}}},
		"contents":[{"musicTwoRowItemRenderer":{"title":{"runs":[{"text":"Card %d"}]},"navigationEndpoint":{"browseEndpoint":{"browseId":"MPREb_test"}}}}]}}]%s}}}`, title, page, next)
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(reply)), Request: request}, nil
}

func TestAnOldHomeKeepsTheShelvesAddedToIt(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		pages := rapid.IntRange(2, 5).Draw(t, "pages")
		more := rapid.IntRange(1, pages-1).Draw(t, "more")
		a := changingApp(r, longHome{pages})
		tt := open(r, a, "/home")
		for range more {
			a.loadMore()
			tt.Frame()
		}
		old := a.page.Peek().loadedAt.Add(-pageCacheTTL)
		a.page.Peek().loadedAt = old
		a.router.Push("/explore")
		tt.Frame()
		a.router.Back()
		tt.Frame()
		p := a.page.Peek()
		titles := []string{"Quick picks"}
		for i := range more {
			titles = append(titles, fmt.Sprintf("Shelf %d", i+1))
		}
		var got []string
		for _, section := range p.feed.sections {
			got = append(got, section.Title)
		}
		r.must(p.loadedAt.After(old) && slices.Equal(got, titles) && (p.feed.more != "") == (more+1 < pages), "home came back with %q (more %q), want %q", got, p.feed.more, titles)
	})
}
