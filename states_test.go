package main

import (
	"errors"
	"io"
	"net/http"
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
		return youtube.NewClient(youtube.Options{APIKey: "test", HTTPClient: &http.Client{Transport: s}, CookieAuth: auth})
	}
	a.account.newClient, a.account.public = make, make(nil)
	if signedIn {
		auth, _ := youtube.NewCookieAuth("SAPISID=test", youtube.CookieOptions{})
		a.account.session.Set(&session{client: make(auth), cookie: "SAPISID=test"})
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
		a.account.session.Set(&session{client: client, cookie: "SAPISID=test"})
		tt := open(tb, a, "/library")
		mustShow(t, tt, "Liked Music", "Could not load your whole library")
		mustNotShow(t, tt, "Could not load this page", "Your library is empty")
		if a.page.Peek().fresh(time.Now()) || a.knownPlaylists.client == client {
			t.Fatal("a short library was kept as the whole one")
		}
	})
}
