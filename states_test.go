package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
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

// changingPlaylist is a playlist that YouTube may change or stop sending, and
// counts what is read.
type changingPlaylist struct {
	integrationsPlaylistMusic
	err   error
	reads int
}

func (m *changingPlaylist) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Body == nil {
		request.Body = http.NoBody
	}
	if strings.HasSuffix(request.URL.Path, "/browse") {
		if m.reads++; m.err != nil {
			return nil, m.err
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

		switch rapid.SampledFrom([]string{"answered", "filtered", "failed", "left", "signed out", "switched", "rated"}).Draw(t, "then") {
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
		case "switched":
			// The first account's like is still going out as the other one comes.
			a.toggleLike(before[0])
			other := &changingPlaylist{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks("other", 3), pageSize: 3}}
			auth, _ := youtube.NewCookieAuth("SAPISID=other", youtube.CookieOptions{})
			a.useSession(&session{client: youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: other}, CookieAuth: auth})}, sessionSource{})
			tt.Frame()
			r.must(len(a.page.Peek().playable) == 0 && a.pages.Len() == 0, "switching left the first account's songs: %q", tt.Texts())
			for len(held) > 0 {
				step()
			}
			r.must(shows(other.tracks) && len(a.writing) == 0, "switched, the page shows %v with %v going out", ids(a.page.Peek().playable), a.writing)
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

// A playlist edit that YouTube answers after the listener left leaves no page
// from before it to go back to.
func TestPlaylistEditsDropThePagesFromBefore(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		m := &changingPlaylist{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks("one", rapid.IntRange(2, 9).Draw(t, "songs")), pageSize: 9}}
		a := changingApp(r, m)
		tt := open(r, a, "/playlist/VLPL_rapid")
		a.router.Push("/library")
		tt.Frame()
		library := a.page.Peek()
		refreshing := rapid.Bool().Draw(t, "the library loads again meanwhile")
		if refreshing {
			a.router.Push("/settings")
			tt.Frame()
			library.loadedAt = library.loadedAt.Add(-pageCacheTTL)
		}
		old := library.loadedAt
		var held []func()
		a.run = func(work func()) { held = append(held, work) }
		if refreshing {
			a.router.Back()
			tt.Frame()
		}
		switch rapid.SampledFrom([]string{"remove", "create", "delete"}).Draw(t, "edit") {
		case "remove":
			gone := m.tracks[0]
			gone.PlaylistSetID = "set"
			a.removeFromPlaylist("VLPL_rapid", gone)
		case "create":
			a.openNewPlaylist(youtube.MusicItem{})
			a.newPlaylist.Peek().name.Set("Brand new")
			a.createNewPlaylist()
		case "delete":
			a.askDeletePlaylist("PL_rapid", "Rapid playlist")
			a.confirmDeletePlaylist()
		}
		if refreshing {
			held[0]()
			r.must(library.loadedAt.Equal(old), "an answer from before the edit reached the library")
			held = held[1:]
		}
		a.router.Push("/explore")
		tt.Frame()
		for len(held) > 0 {
			work := held[0]
			held = held[1:]
			work()
		}
		a.run = func(work func()) { work() }
		m.tracks = m.tracks[1:]
		for _, path := range []string{"/library", "/playlist/VLPL_rapid"} {
			reads := m.reads
			a.router.Push(path)
			tt.Frame()
			r.must(m.reads > reads, "%s from before the edit came back", path)
		}
		r.must(slices.Equal(ids(a.page.Peek().playable), ids(m.tracks)), "the playlist shows %v", ids(a.page.Peek().playable))
	})
}

// A rating given while the library or Liked Music shows makes the next visit
// load it again. Another playlist only takes the rating.
func TestRatingOnAPageThatListsRatingsLoadsItAgain(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		m := &changingPlaylist{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks("one", 3), pageSize: 3}}
		a := changingApp(r, m)
		path := rapid.SampledFrom([]string{"/library", "/playlist/VLLM", "/playlist/VLPL_rapid"}).Draw(t, "path")
		tt := open(r, a, path)
		p := a.page.Peek()
		r.must(p.loaded(), "%s did not load: %q", path, tt.Texts())
		rated := rapid.Bool().Draw(t, "rated")
		if rated {
			a.toggleRating(m.tracks[0], rapid.SampledFrom([]youtube.LikeStatus{youtube.Liked, youtube.Disliked}).Draw(t, "rating"))
		}
		a.router.Push("/settings")
		tt.Frame()
		reads := m.reads
		a.router.Back()
		tt.Frame()
		want := rated && path != "/playlist/VLPL_rapid"
		r.must(a.page.Peek() == p && (m.reads > reads) == want, "back on %s after rated=%v read %d pages, want a load: %v", path, rated, m.reads-reads, want)
	})
}
