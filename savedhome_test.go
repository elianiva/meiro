package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"pgregory.net/rapid"

	"github.com/elianiva/meiro/internal/cookies"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/youtube"
)

// person is who starts Meiro: nobody signed in without a cookie.
type person struct{ cookie, channel string }

func (p person) email() string {
	if p.cookie == "" {
		return ""
	}
	return p.cookie[:1] + "@example.test"
}

// homeMusic sends everyone a Home of their own, its cards named after them
// and rev.
type homeMusic struct {
	rev       string
	shelves   int
	down      error
	noMenu    bool // only what names the account does not answer
	refused   bool
	other     bool // the session turns out to be another account's
	onAccount func()
}

func homeCard(p person, rev string, shelf, card int) string {
	return fmt.Sprintf("%s%s %s %d-%d", p.cookie, p.channel, rev, shelf, card)
}

func (m *homeMusic) RoundTrip(request *http.Request) (*http.Response, error) {
	var body []byte
	if request.Body != nil {
		body, _ = io.ReadAll(request.Body)
		request.Body = io.NopCloser(strings.NewReader(string(body)))
	}
	reply := func(status int, text string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(text)), Request: request}, nil
	}
	who := person{strings.TrimPrefix(request.Header.Get("Cookie"), "SAPISID="), request.Header.Get("X-Goog-PageId")}
	menu, home := strings.HasSuffix(request.URL.Path, "/account_menu"), strings.Contains(string(body), "FEmusic_home")
	if menu && m.onAccount != nil {
		m.onAccount()
	}
	switch {
	case m.down != nil:
		return nil, m.down
	case menu && m.noMenu:
		return nil, errors.New("connection reset by peer")
	case menu && m.refused:
		return reply(http.StatusUnauthorized, "refused")
	case menu:
		email := who.email()
		if m.other {
			email = "other@example.test"
		}
		return reply(http.StatusOK, `{"activeAccountHeaderRenderer":{"accountName":{"simpleText":"Me"},"email":{"simpleText":"`+email+`"}}}`)
	case !home:
		return fakeMusic{}.RoundTrip(request)
	}
	var shelves []string
	for i := range m.shelves {
		var cards []string
		for j := range 12 {
			cards = append(cards, fmt.Sprintf(`{"musicTwoRowItemRenderer":{"title":{"runs":[{"text":%q}]},"navigationEndpoint":{"watchEndpoint":{"videoId":%q}}}}`,
				homeCard(who, m.rev, i, j), fmt.Sprintf("%s-%d-%d", m.rev, i, j)))
		}
		// Mixed with an album, so that every shelf has cards rather than columns.
		cards = append(cards, `{"musicTwoRowItemRenderer":{"title":{"runs":[{"text":"Album"}]},"navigationEndpoint":{"browseEndpoint":{"browseId":"MPREb_test"}}}}`)
		shelves = append(shelves, fmt.Sprintf(`{"musicCarouselShelfRenderer":{"header":{"musicCarouselShelfBasicHeaderRenderer":{"title":{"runs":[{"text":"Shelf %d"}]}}},"contents":[%s]}}`, i, strings.Join(cards, ",")))
	}
	return reply(http.StatusOK, `{"contents":{"sectionListRenderer":{"contents":[`+strings.Join(shelves, ",")+`],"continuations":[{"nextContinuationData":{"continuation":"home-more"}}]}}}`)
}

// homeStart is one start of Meiro on the files in dir. What it does in the
// background waits for step.
type homeStart struct {
	*rootUIRapidTB
	*app
	tt   *ui.Tester
	held []func()
}

func startHome(r *rootUIRapidTB, dir string, m *homeMusic, who person, viewFirst bool) *homeStart {
	a := newTestApp(r)
	h := &homeStart{rootUIRapidTB: r, app: a}
	a.run = func(work func()) { h.held = append(h.held, work) }
	a.home.path = filepath.Join(dir, "home.json")
	r.Cleanup(a.home.writer.Wait)
	a.settings = settings.Defaults()
	a.settings.Channel, a.settings.AccountEmail = who.channel, who.email()
	store := &memoryStore{}
	if who.cookie != "" {
		store.cookie = "SAPISID=" + who.cookie
	}
	a.account.creds.store = store
	a.account.sources = func() []cookies.Source { return nil }
	a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
		return youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: m}, CookieAuth: auth})
	}
	a.account.public = a.account.newClient(nil)
	if !viewFirst {
		a.restoreAccount()
	}
	h.tt = newTester(r, a.view, 1000, 700)
	h.tt.Frame()
	if viewFirst {
		a.restoreAccount()
		slices.Reverse(h.held) // the credentials are read before Home answers
	}
	return h
}

func (h *homeStart) next() (work func()) {
	h.Helper()
	h.must(len(h.held) > 0, "nothing runs in the background")
	work = h.held[0]
	h.held = h.held[1:]
	return work
}

// restore runs the restore of the session. onAccount can draw frames in it.
func (h *homeStart) restore() {
	h.next()()
	h.tt.Frame()
}

// step runs what comes next in the window, where its answer lands too.
func (h *homeStart) step() {
	h.ctx.Post(h.next())
	h.tt.Frame()
}

func (h *homeStart) settle() {
	for len(h.held) > 0 {
		h.step()
	}
	h.home.writer.Wait()
}

func (h *homeStart) file() string {
	h.home.writer.Wait()
	data, err := os.ReadFile(h.home.path)
	h.must(err == nil || errors.Is(err, os.ErrNotExist), "reading the file: %v", err)
	return string(data)
}

var people = []person{{}, {"alice", ""}, {"alice", "UC-brand"}, {"again", ""}, {"bob", ""}}

func drawHomeMusic(t *rapid.T) *homeMusic {
	resetFakes()
	return &homeMusic{rev: "old", shelves: rapid.IntRange(4, 12).Draw(t, "shelves")}
}

// The Home of the last run shows before YouTube answers, to whom it was sent
// and to nobody else.
func TestSavedHomeShowsOnlyToWhomItWasSent(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		dir, m := r.TempDir(), drawHomeMusic(t)
		first, second := rapid.SampledFrom(people).Draw(t, "first"), rapid.SampledFrom(people).Draw(t, "second")
		one := startHome(r, dir, m, first, rapid.Bool().Draw(t, "view first"))
		one.settle()
		file := one.file()
		info, err := os.Stat(one.home.path)
		r.must(err == nil && info.Mode().Perm() == 0o600, "the file is %v, %v", info, err)
		r.must(strings.Contains(file, homeCard(first, "old", 0, 0)) && (first.cookie == "" || !strings.Contains(file, "SAPISID") && !strings.Contains(file, first.email())), "the file has %s", file)

		m.rev = "new"
		switch rapid.SampledFrom([]string{"none", "all", "account"}).Draw(t, "fails") {
		case "all":
			m.down = errors.New("no such host")
		case "account":
			m.noMenu = second.cookie != ""
		}
		two := startHome(r, dir, m, second, rapid.Bool().Draw(t, "view first again"))
		old, seen := homeCard(first, "old", 0, 0), false
		look := func() { two.tt.Frame(); seen = seen || two.tt.HasText(old) }
		meanwhile := rapid.Bool().Draw(t, "Home answers first")
		m.onAccount = func() { // the session is not back yet
			look()
			if meanwhile {
				two.settle()
				r.must(first != second || two.tt.HasText(old), "%+v lost the saved Home before the session came: %q", second, two.tt.Texts())
			}
		}
		two.restore()
		m.onAccount = nil
		look()
		r.must(seen == (first == second), "%+v saw %q: %v, sent to %+v", second, old, seen, first)
		two.settle()
		if (m.down != nil || m.noMenu) && rapid.Bool().Draw(t, "signs in later") {
			m.down, m.noMenu = nil, false
			from := sessionSource{channel: second.channel, email: second.email()}
			s, err := two.account.openSession(context.Background(), "SAPISID="+cmp.Or(second.cookie, "bob"), from)
			r.must(err == nil, "signing in: %v", err)
			two.useSession(s, from)
			two.tt.Frame()
			two.settle()
			second.cookie = cmp.Or(second.cookie, "bob")
		}
		if m.down != nil {
			r.must(two.tt.HasText(old) == (first == second) && two.tt.HasText("You are offline") == (first != second), "offline %+v sees %q", second, two.tt.Texts())
			r.must(strings.Contains(two.file(), old) == (first == second), "offline, the file has %q", two.file())
			r.must(first != second || two.notice != "", "nothing says that Home is old")
			return
		}
		if m.noMenu {
			// Without the account, what loads is anyone's Home. The account's file
			// stays for the next start, which tries the session again.
			r.must(!two.tt.HasText(old) && two.tt.HasText(homeCard(person{}, "new", 0, 0)), "%+v without a session sees %q", second, two.tt.Texts())
			r.must(strings.Contains(two.file(), old) == (first == second) && !strings.Contains(two.file(), " new "), "without a session, the file has %q", two.file())
			return
		}
		r.must(!two.tt.HasText(old) && two.tt.HasText(homeCard(second, "new", 0, 0)), "%+v ends up with %q", second, two.tt.Texts())
		r.must(!strings.Contains(two.file(), old) && strings.Contains(two.file(), homeCard(second, "new", 0, 0)), "the file has %q", two.file())
	})
}

// The next start does not offer a playlist deleted in this one.
func TestTheSavedHomeForgetsADeletedPlaylist(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		m := &editedPlaylist{changingPlaylist: changingPlaylist{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks("one", 3), pageSize: 9}}}
		a := changingApp(r, m)
		a.home.path = filepath.Join(r.TempDir(), "home.json")
		r.Cleanup(a.home.writer.Wait)
		tt := open(r, a, "/home")
		saved := func(title string) bool {
			a.home.writer.Wait()
			data, _ := os.ReadFile(a.home.path)
			return strings.Contains(string(data), title)
		}
		r.must(saved("Rapid playlist"), "Home was not saved")
		a.router.Push(rapid.SampledFrom([]string{"/home", "/library", "/playlist/VLPL_rapid"}).Draw(t, "deleted from"))
		tt.Frame()
		refused := rapid.Bool().Draw(t, "refused")
		refuseWrites.Store(refused)
		a.askDeletePlaylist("PL_rapid", "Rapid playlist")
		a.confirmDeletePlaylist()
		tt.Frame()
		r.must(saved("Rapid playlist") == refused && saved("Other playlist"), "refused %v: the saved Home has the playlist %v, the other %v", refused, saved("Rapid playlist"), saved("Other playlist"))
	})
}

// However a session ends, its Home leaves the screen and the disk, also while
// it still waits to be refreshed.
func TestTheSavedHomeGoesWithTheSession(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		dir, m := r.TempDir(), drawHomeMusic(t)
		alice := person{"alice", ""}
		startHome(r, dir, m, alice, true).settle()
		m.rev = "new"
		cut := filepath.Join(dir, "home.json.1.tmp") // a crash during a write
		r.must(os.WriteFile(cut, nil, 0o600) == nil, "could not write %s", cut)
		end := rapid.SampledFrom([]string{"refused", "other account", "sign out", "expired", "switched"}).Draw(t, "end")
		m.refused, m.other = end == "refused", end == "other account"
		h := startHome(r, dir, m, alice, rapid.Bool().Draw(t, "view first"))
		elsewhere := rapid.Bool().Draw(t, "on another page")
		if elsewhere {
			h.router.Push("/explore")
			h.tt.Frame()
		}
		h.step()
		if rapid.Bool().Draw(t, "refreshed") {
			h.settle()
		}
		m.down = nil
		switch end {
		case "sign out":
			h.signOut()
		case "expired":
			h.expireSession()
		case "switched":
			h.switchChannel(youtube.AccountChannel{Name: "Brand", ChannelID: "UC-brand"}, false)
			h.settle()
		}
		h.tt.Frame()
		gone := func(when string) {
			for _, rev := range []string{"old", "new"} {
				card := homeCard(alice, rev, 0, 0)
				r.must(!h.tt.HasText(card) && !strings.Contains(h.file(), card), "%s, %s: %q is on screen %v or in the file", end, when, card, h.tt.HasText(card))
			}
		}
		gone("at once")
		h.settle()
		if elsewhere {
			h.router.Push("/home")
			h.tt.Frame()
			gone("back on Home")
			h.settle()
		}
		gone("later")
		_, err := os.Stat(cut)
		r.must(errors.Is(err, os.ErrNotExist), "%s: %s stays: %v", end, cut, err)
		r.must(h.tt.HasText(" new 0-0"), "%s: Home did not load: %q", end, h.tt.Texts())
	})
}

// A file that cannot be read leaves the start as it is without one.
func TestAnUnreadableSavedHomeIsIgnored(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		dir, m := r.TempDir(), drawHomeMusic(t)
		who := rapid.SampledFrom(people).Draw(t, "who")
		one := startHome(r, dir, m, who, true)
		one.settle()
		file := one.file()
		switch rapid.SampledFrom([]string{"missing", "cut", "noise", "old", "empty", "huge"}).Draw(t, "broken") {
		case "missing":
			r.must(os.Remove(one.home.path) == nil, "could not remove the file")
		case "cut":
			file = file[:rapid.IntRange(0, len(file)-1).Draw(t, "length")]
		case "noise":
			file = string(rapid.SliceOf(rapid.Byte()).Draw(t, "bytes"))
		case "old":
			file = strings.Replace(file, `"version":1`, `"version":0`, 1)
		case "huge":
			file += strings.Repeat(" ", savedHomeBytes)
		case "empty":
			file = `{"version":1,"account":"","shelves":null}`
		}
		if _, err := os.Stat(one.home.path); err == nil {
			r.must(os.WriteFile(one.home.path, []byte(file), 0o600) == nil, "could not write the file")
		}
		m.rev = "new"
		h := startHome(r, dir, m, who, rapid.Bool().Draw(t, "view first"))
		look := func() { h.tt.Frame(); r.must(!h.tt.HasText(" old 0-0"), "a broken file shows %q", h.tt.Texts()) }
		m.onAccount = look
		h.restore()
		look()
		h.settle()
		r.must(h.tt.HasText(homeCard(who, "new", 0, 0)) && h.notice == "" && strings.Contains(h.file(), homeCard(who, "new", 0, 0)), "Home shows %q, the notice %q", h.tt.Texts(), h.notice)
	})
}

// A new Home takes the place of the saved one only where nobody loses their
// place, and never puts another card under a click.
func TestANewHomeWaitsForWhoeverUsesTheSavedOne(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		dir, m := r.TempDir(), drawHomeMusic(t)
		who := person{"alice", ""}
		startHome(r, dir, m, who, true).settle()
		m.rev = "new"
		h := startHome(r, dir, m, who, rapid.Bool().Draw(t, "view first"))
		h.step() // restores the session, and starts the refresh
		tt, u := h.tt, integrationUI{r, h.tt}
		card := homeCard(who, "old", 0, 0)
		old, fresh := func() bool { return tt.HasText(" old ") }, func() bool { return tt.HasText(" new ") && !tt.HasText(" old ") }
		r.must(old(), "the saved Home does not show: %q", tt.Texts())
		at := u.find(card)
		point := ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2}
		var back func()
		switch use := rapid.SampledFrom([]string{"nothing", "down the page", "along a shelf", "in a menu", "pressing", "about to click", "failing"}).Draw(t, "use"); use {
		case "nothing":
			h.settle()
			r.must(fresh(), "the new Home did not show: %q", tt.Texts())
			return
		case "pressing":
			tt.Press(point, 0)
			h.settle()
			tt.Release(point)
			tt.Frame()
			r.must(fresh() && h.current.Peek().VideoID == "", "a press on the old card played %q", h.current.Peek().VideoID)
			return
		case "about to click":
			h.settle()
			tt.ClickAt(point)
			tt.Frame()
			r.must(fresh() && h.current.Peek().VideoID == "", "a click meant for the old card played %q", h.current.Peek().VideoID)
			tt.Advance(2 * homeSettle)
			tt.Frame()
			tt.ClickAt(point)
			r.must(h.current.Peek().VideoID == "new-0-0", "Home takes no clicks any more: playing %q", h.current.Peek().VideoID)
			return
		case "failing":
			m.down = errors.New("connection reset by peer")
			h.settle()
			r.must(old() && strings.Contains(h.notice, "Could not refresh Home") && !tt.HasText("Retry"), "a failed refresh shows %q, says %q", tt.Texts(), h.notice)
			return
		case "down the page":
			middle, down := ui.Point{X: 500, Y: 400}, float32(rapid.IntRange(1, 400).Draw(t, "down"))
			tt.Scroll(middle, 0, down)
			back = func() { tt.Scroll(middle, 0, -down) }
		case "along a shelf":
			shelf := h.carousel("/home#0")
			shelf.Page(1)
			tt.Advance(1e9)
			back = func() { shelf.Page(-1) }
		case "in a menu":
			tt.PressButton(point, 1, 1)
			tt.ReleaseButton(point, 1)
			back = func() { tt.Key(0, ui.KeyEscape) }
		}
		tt.Frame()
		place := h.page.Peek().scroll.Y()
		h.settle()
		r.must(old() && h.page.Peek().scroll.Y() == place, "the page changed under its reader: %q", tt.Texts())
		r.must(strings.Contains(h.file(), homeCard(who, "new", 0, 0)), "the new Home was not saved")
		if rapid.Bool().Draw(t, "rated meanwhile") {
			// What waits is from before the rating, so it never shows, and Home is
			// asked for again.
			h.toggleLike(youtube.MusicItem{VideoID: "old-0-0", Title: "Old"})
			back()
			tt.Advance(1e9)
			tt.Frame()
			r.must(old(), "a Home from before the rating shows: %q", tt.Texts())
			h.settle()
			r.must(fresh(), "Home was not asked for again: %q", tt.Texts())
			return
		}
		back()
		tt.Advance(1e9)
		tt.Frame()
		r.must(fresh(), "the new Home never came: %q", tt.Texts())
	})
}

// The saved Home knows of a song what the loaded one did, with the ratings and
// saves made since, and hides what the settings hide.
func TestTheSavedHomeKeepsRatingsAndFilters(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		resetFakes()
		n := 0
		item := rapid.Custom(func(t *rapid.T) youtube.MusicItem {
			n++
			artist := rapid.SampledFrom([]string{"UCgood", "UCbad"}).Draw(t, "artist")
			it := youtube.MusicItem{
				VideoID: fmt.Sprintf("song-%d", n), Title: fmt.Sprintf("<Song %d>", n), Kind: youtube.KindTrack, Artist: artist, BrowseID: artist,
				Like:            rapid.SampledFrom([]youtube.LikeStatus{youtube.LikeUnknown, youtube.Liked, youtube.Indifferent, youtube.Disliked}).Draw(t, "like"),
				AIDisclosure:    rapid.SampledFrom([]youtube.AIDisclosure{youtube.AIUnknown, youtube.AINone, youtube.AIAlteredOrGenerated}).Draw(t, "ai"),
				ProgressPercent: rapid.IntRange(0, 100).Draw(t, "progress"),
			}
			if rapid.Bool().Draw(t, "in a library") {
				it.Library = &youtube.LibraryState{ID: fmt.Sprintf("PL%d", n), Saved: rapid.Bool().Draw(t, "saved")}
			}
			return it
		})
		sections := []youtube.MusicSection{
			{Title: "One", Kind: "musicCarouselShelfRenderer", Items: rapid.SliceOfN(item, 1, 4).Draw(t, "one")},
			{Title: "Two", Kind: "musicCarouselShelfRenderer", Items: rapid.SliceOfN(item, 1, 4).Draw(t, "two")},
		}
		dir, who := r.TempDir(), person{"alice", ""}
		m := &homeMusic{}
		one := startHome(r, dir, m, who, true)
		one.settle()
		one.saveHome(one.client(), &youtube.BrowseResult{Sections: copySections(sections)})
		first := &sections[0].Items[0]
		refuseWrites.Store(rapid.Bool().Draw(t, "refused"))
		switch rapid.SampledFrom([]string{"", "rated", "saved"}).Draw(t, "change") {
		case "rated":
			one.toggleRating(*first, youtube.Disliked)
			switch {
			case refuseWrites.Load():
			case first.Like == youtube.Disliked:
				first.Like = youtube.Indifferent
			default:
				first.Like = youtube.Disliked
			}
		case "saved":
			if first.Library != nil {
				one.toggleLibrary(*first.Library, "One")
				first.Library = &youtube.LibraryState{ID: first.Library.ID, Saved: first.Library.Saved != !refuseWrites.Load()}
			}
		}
		one.settle()

		m.down = errors.New("no such host")
		two := startHome(r, dir, m, who, false)
		two.settings.ExcludeAIGenerated = rapid.Bool().Draw(t, "exclude AI")
		if rapid.Bool().Draw(t, "block") {
			two.settings.BlockedArtists = []settings.BlockedArtist{{ID: "UCbad"}}
		}
		two.settle()
		r.must(reflect.DeepEqual(two.page.Peek().feed.sections, sections), "saved %+v, shows %+v", sections, two.page.Peek().feed.sections)
		two.page.Peek().changed()
		two.tt.Frame()
		for _, item := range slices.Concat(sections[0].Items, sections[1].Items) {
			hidden := two.settings.ExcludeAIGenerated && item.AIDisclosure == youtube.AIAlteredOrGenerated || len(two.settings.BlockedArtists) > 0 && item.BrowseID == "UCbad"
			r.must(two.tt.HasText(item.Title) != hidden, "%q shows: %v, hidden: %v", item.Title, two.tt.HasText(item.Title), hidden)
		}
	})
}
