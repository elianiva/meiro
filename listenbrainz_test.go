package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/secretfile"
)

type lbRequest struct {
	path, auth, kind string
	listens          []map[string]any
}

type fakeListenBrainz struct {
	mu       sync.Mutex
	requests []lbRequest
	refuse   string // a token answered with 401
}

func (f *fakeListenBrainz) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ListenType string           `json:"listen_type"`
		Payload    []map[string]any `json:"payload"`
	}
	data, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(data, &body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, lbRequest{r.URL.Path, r.Header.Get("Authorization"), body.ListenType, body.Payload})
	if r.Header.Get("Authorization") == "Token "+f.refuse {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"error":"Invalid authorization token."}`))
		return
	}
	if strings.HasSuffix(r.URL.Path, "/validate-token") {
		_, _ = w.Write([]byte(`{"code":200,"message":"Token valid.","valid":true,"user_name":"neo"}`))
		return
	}
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func (f *fakeListenBrainz) sent(kind string) []lbRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []lbRequest
	for _, r := range f.requests {
		if r.kind == kind {
			out = append(out, r)
		}
	}
	return out
}

// listenBrainzApp is scrobbleApp, with ListenBrainz on a server whose API
// is under /apis/listenbrainz but not yet connected.
func listenBrainzApp(t *testing.T) (*app, *fakeScrobbler, *fakeListenBrainz, string) {
	t.Helper()
	a, lastFM, dir := scrobbleApp(t)
	f := &fakeListenBrainz{}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	a.openListenBrainz(secretfile.File{Path: filepath.Join(dir, "lb-token"), Keychain: secretfile.NoKeychain{}, Name: "lb"}, filepath.Join(dir, "lb-pending.json"), "test")
	t.Cleanup(a.scrobble.lb.outbox.Wait)
	return a, lastFM, f, server.URL + "/apis/listenbrainz"
}

func TestAPlayGoesToEveryServiceThatIsOn(t *testing.T) {
	a, lastFM, f, root := listenBrainzApp(t)
	a.settings.ListenBrainzUser, a.settings.ListenBrainzURL, a.scrobble.lb.token = "neo", root, "TOK"

	a.beginListen(song("a"), false)
	listenTo(a, 3*time.Minute)
	listenTo(a, 3*time.Minute)
	now, single := f.sent("playing_now"), f.sent("single")
	if len(now) != 1 || len(single) != 1 {
		t.Fatalf("%d playing now and %d listens, want one each: %+v", len(now), len(single), f.requests)
	}
	if single[0].path != "/apis/listenbrainz/1/submit-listens" || single[0].auth != "Token TOK" {
		t.Errorf("listen went to %s with %q", single[0].path, single[0].auth)
	}
	if got := single[0].listens[0]["listened_at"]; got != 1772366400.0 {
		t.Errorf("listened_at = %v, want the play's start", got)
	}
	if len(lastFM.called("track.scrobble")) != 1 {
		t.Errorf("Last.fm got %d scrobbles, want 1", len(lastFM.called("track.scrobble")))
	}

	a.setListenBrainzPaused(true)
	if a.scrobble.listen == nil {
		t.Error("pausing ListenBrainz stopped the listen Last.fm still follows")
	}
	a.beginListen(song("b"), false)
	listenTo(a, 3*time.Minute)
	if len(f.sent("single")) != 1 || len(f.sent("playing_now")) != 1 || a.scrobble.lb.outbox.Len() != 0 {
		t.Errorf("ListenBrainz got plays while paused: %+v", f.requests)
	}
	if len(lastFM.called("track.scrobble")) != 2 {
		t.Error("pausing ListenBrainz stopped Last.fm")
	}

	a.setLastFMPaused(true)
	a.setListenBrainzPaused(false)
	a.beginListen(song("c"), false)
	listenTo(a, 3*time.Minute)
	if len(f.sent("single")) != 2 || len(lastFM.called("track.scrobble")) != 2 || len(lastFM.called("track.updateNowPlaying")) != 2 {
		t.Errorf("with only ListenBrainz on: %d listens, Last.fm %d scrobbles", len(f.sent("single")), len(lastFM.called("track.scrobble")))
	}
}

func TestConnectingListenBrainzOnACustomServer(t *testing.T) {
	a, _, f, root := listenBrainzApp(t)
	a.settings.LastFMUser = ""
	a.router.Push("/settings")
	tt := newTester(t, a.view, 1000, 4400)
	tt.Frame()
	if got := a.scrobble.lb.urlText.Peek(); got != "https://api.listenbrainz.org" {
		t.Errorf("the server field starts at %q, want listenbrainz.org", got)
	}
	if err := tt.Click("Connect ListenBrainz"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Enter your user token") || len(f.requests) != 0 {
		t.Fatalf("connecting without a token: %q, %d requests", tt.Texts(), len(f.requests))
	}
	for field, text := range map[string]string{"Server": root + "/1/", "User token": "TOK"} {
		if err := tt.Focus(field); err != nil {
			t.Fatal(err)
		}
		tt.Command("selectAll")
		tt.Type(text)
	}
	tt.Frame()
	if tt.HasText("Enter your user token") {
		t.Error("the error stayed after the token was typed")
	}
	if err := tt.Click("Connect ListenBrainz"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(f.requests) != 1 || f.requests[0].path != "/apis/listenbrainz/1/validate-token" || f.requests[0].auth != "Token TOK" {
		t.Fatalf("requests = %+v, want one token check at the server typed", f.requests)
	}
	if a.settings.ListenBrainzUser != "neo" || a.settings.ListenBrainzURL != root || !a.scrobbling() {
		t.Fatalf("user %q at %q: connecting turns scrobbling on", a.settings.ListenBrainzUser, a.settings.ListenBrainzURL)
	}
	if token, err := a.scrobble.lb.store.Load(context.Background()); err != nil || token != "TOK" {
		t.Errorf("saved token = %q, %v", token, err)
	}
	a.saver.Wait()
	if data := readFile(t, a.saver.Path); strings.Contains(data, "TOK") || !strings.Contains(data, `"listenbrainzUser": "neo"`) {
		t.Errorf("settings file holds %s: the user belongs there, the token does not", data)
	}
	tt.Frame()
	if !tt.HasText("Connected as neo") {
		t.Fatalf("settings do not show the connection: %q", tt.Texts())
	}

	f.refuse = "TOK"
	a.beginListen(song("a"), false)
	listenTo(a, 3*time.Minute)
	if !a.scrobble.lb.reconnect || a.scrobble.lb.outbox.Len() != 1 {
		t.Fatalf("reconnect %t, pending %d: a refused token keeps the play", a.scrobble.lb.reconnect, a.scrobble.lb.outbox.Len())
	}
	tt.Frame()
	if err := tt.Focus("User token"); err != nil {
		t.Fatalf("no field for a new token: %v, %q", err, tt.Texts())
	}
	tt.Type("NEW")
	if err := tt.Click("Reconnect"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.scrobble.lb.reconnect || a.scrobble.lb.token != "NEW" || a.scrobble.lb.outbox.Len() != 0 {
		t.Fatalf("after a new token: reconnect %t, token %q, pending %d", a.scrobble.lb.reconnect, a.scrobble.lb.token, a.scrobble.lb.outbox.Len())
	}
	if last := f.sent("single"); len(last) == 0 || last[len(last)-1].auth != "Token NEW" {
		t.Errorf("the waiting play was not sent with the new token: %+v", f.requests)
	}

	if err := tt.Click("Disconnect"); err != nil {
		t.Fatal(err)
	}
	if a.settings.ListenBrainzUser != "" || a.scrobble.lb.token != "" || a.scrobbling() {
		t.Errorf("after disconnecting: user %q, token %q", a.settings.ListenBrainzUser, a.scrobble.lb.token)
	}
	if _, err := a.scrobble.lb.store.Load(context.Background()); !errors.Is(err, secretfile.ErrNotSaved) {
		t.Errorf("the token is still saved: %v", err)
	}
}
