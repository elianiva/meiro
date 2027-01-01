package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/lastfm"
	"github.com/elianiva/meiro/internal/listenbrainz"
	"github.com/elianiva/meiro/internal/secretfile"
)

type lbRequest struct {
	path, auth string
}

type fakeListenBrainz struct {
	mu       sync.Mutex
	requests []lbRequest
	refuse   string // a token answered with 401
	reject   bool   // answer every submission with 400
}

func (f *fakeListenBrainz) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	auth := r.Header.Get("Authorization")
	f.requests = append(f.requests, lbRequest{r.URL.Path, auth})
	if auth == "Token "+f.refuse {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"error":"Invalid authorization token."}`))
		return
	}
	if f.reject {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":400,"error":"Invalid JSON document submitted."}`))
		return
	}
	if strings.HasSuffix(r.URL.Path, "/validate-token") {
		_, _ = w.Write([]byte(`{"code":200,"message":"Token valid.","valid":true,"user_name":"neo"}`))
		return
	}
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func (f *fakeListenBrainz) all() []lbRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]lbRequest(nil), f.requests...)
}

func listenBrainzApp(t testing.TB) (*app, *fakeScrobbler, *fakeListenBrainz, string) {
	a, lastFM, dir := scrobbleApp(t)
	f := &fakeListenBrainz{}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	a.openListenBrainz(secretfile.File{Path: filepath.Join(dir, "lb-token"), Keychain: secretfile.NoKeychain{}, Name: "lb"}, filepath.Join(dir, "lb-pending.json"), "test")
	t.Cleanup(a.scrobble.lb.outbox.Wait)
	return a, lastFM, f, server.URL + "/apis/listenbrainz"
}

func TestAPlayReachesEveryServiceThatIsOn(t *testing.T) {
	a, lastFM, f, root := listenBrainzApp(t)
	a.settings.ListenBrainzURL, a.scrobble.lb.token = root, "TOK"
	users, paused := map[string]string{"off": "", "paused": "neo", "on": "neo"}, map[string]bool{"paused": true}
	tear.Check(t, func(t *tear.T) {
		lf, lb := tear.SampledFrom([]string{"off", "paused", "on"}).Draw(t, "lastfm"), tear.SampledFrom([]string{"off", "paused", "on"}).Draw(t, "listenbrainz")
		a.settings.LastFMUser, a.settings.LastFMPaused, a.settings.ListenBrainzUser, a.settings.ListenBrainzPaused = users[lf], paused[lf], users[lb], paused[lb]
		fmScrobbles, fmPlays, beforeLB := len(lastFM.called("track.scrobble")), len(lastFM.called("track.updateNowPlaying")), len(f.all())
		a.beginListen(song(fmt.Sprintf("on-%s-%s", lf, lb)), false)
		listenTo(a, 3*time.Minute)
		onFM, onLB := lf == "on", lb == "on"
		all := f.all()
		scrobbles, plays := len(lastFM.called("track.scrobble"))-fmScrobbles, len(lastFM.called("track.updateNowPlaying"))-fmPlays
		reqs := all[beforeLB:]
		wantScrobbles, wantReqs := 0, 0
		if onFM {
			wantScrobbles = 1
		}
		if onLB {
			wantReqs = 2
		}
		if scrobbles != wantScrobbles || plays != scrobbles || len(reqs) != wantReqs ||
			onLB && (reqs[0].path != "/apis/listenbrainz/1/submit-listens" || reqs[0].auth != "Token TOK") {
			t.Fatalf("Last.fm %s (%d scrobbles, %d now playing), ListenBrainz %s (%+v); want every service on reached once", lf, scrobbles, plays, lb, reqs)
		}
	})
}

func TestListenBrainzServerAddressIsNormalized(t *testing.T) {
	a, _, f, root := listenBrainzApp(t)
	base := strings.TrimSuffix(root, "/apis/listenbrainz")
	a.settings.LastFMUser = ""
	tear.Check(t, func(t *tear.T) {
		path, tail, pad := tear.SampledFrom([]string{"", "/apis/listenbrainz", "/lb", "/custom/team"}).Draw(t, "path"), tear.SampledFrom([]string{"", "/", "/1", "/1/"}).Draw(t, "tail"), tear.SampledFrom([]string{"", " ", "  "}).Draw(t, "pad")
		token := fmt.Sprintf("token-%d", tear.IntRange(1, 9999).Draw(t, "token"))
		raw, want, host := pad+base+path+tail+pad, base+path, strings.TrimPrefix(base, "http://")
		before, lb := len(f.all()), &a.scrobble.lb
		lb.urlText.Set(raw)
		lb.tokenText.Set(token)
		a.settings.ListenBrainzUser, a.settings.ListenBrainzURL = "", ""
		a.connectListenBrainz()
		a.saver.Wait()
		reqs := f.all()[before:]
		saved, err := lb.store.Load(context.Background())
		data, readErr := os.ReadFile(a.saver.Path)
		if len(reqs) != 1 || reqs[0].path != path+"/1/validate-token" || reqs[0].auth != "Token "+token ||
			err != nil || saved != token || a.settings.ListenBrainzUser != "neo" || a.settings.ListenBrainzURL != want || listenbrainz.ServerName(a.settings.ListenBrainzURL) != host || lb.token != token || !a.scrobbling() ||
			readErr != nil || strings.Contains(string(data), token) || !strings.Contains(string(data), `"listenbrainzUser": "neo"`) {
			t.Fatalf("raw %q: requests %+v, user %q url %q server %q saved %q (%v), file %q (%v); want neo at %q (%q) with the token kept out", raw, reqs, a.settings.ListenBrainzUser, a.settings.ListenBrainzURL, listenbrainz.ServerName(a.settings.ListenBrainzURL), saved, err, data, readErr, want, host)
		}
	})
}

func TestAListenBrainzRefusedTokenWaitsForANewOneAndDisconnects(t *testing.T) {
	a, _, f, root := listenBrainzApp(t)
	a.settings.LastFMUser = ""
	tear.Check(t, func(t *tear.T) {
		old, fresh := fmt.Sprintf("OLD%d", tear.IntRange(1, 999).Draw(t, "old")), fmt.Sprintf("NEW%d", tear.IntRange(1, 999).Draw(t, "new"))
		f.mu.Lock()
		f.requests, f.refuse = nil, old
		f.mu.Unlock()
		lb := &a.scrobble.lb
		lb.token, lb.reconnect = old, false
		a.settings.ListenBrainzUser, a.settings.ListenBrainzURL, a.settings.ListenBrainzPaused = "neo", root, false
		a.beginListen(song("refused"), false)
		listenTo(a, 3*time.Minute)
		if !lb.reconnect || lb.outbox.Len() != 1 {
			t.Fatalf("old %s: reconnect %v, pending %d; want the refused play kept", old, lb.reconnect, lb.outbox.Len())
		}
		lb.tokenText.Set(fresh)
		a.connectListenBrainz()
		all := f.all()
		if lb.reconnect || lb.token != fresh || lb.outbox.Len() != 0 || len(all) == 0 || all[len(all)-1].auth != "Token "+fresh || all[len(all)-1].path != "/apis/listenbrainz/1/submit-listens" {
			t.Fatalf("new %s: reconnect %v, token %q, pending %d; want the play sent with the new token", fresh, lb.reconnect, lb.token, lb.outbox.Len())
		}
		a.disconnectListenBrainz()
		if _, err := lb.store.Load(context.Background()); a.settings.ListenBrainzUser != "" || lb.token != "" || a.scrobbling() || !errors.Is(err, secretfile.ErrNotSaved) {
			t.Fatalf("after disconnecting: user %q, token %q, store %v", a.settings.ListenBrainzUser, lb.token, err)
		}
	})
}

func TestPlaysOutlastAServerThatRejectsEverything(t *testing.T) {
	a, _, f, root := listenBrainzApp(t)
	lb := &a.scrobble.lb
	a.settings.ListenBrainzUser, a.settings.ListenBrainzURL, lb.token = "neo", root, "TOK"
	tear.Check(t, func(t *tear.T) {
		n, flushes := tear.IntRange(1, 120).Draw(t, "plays"), tear.IntRange(1, 4).Draw(t, "flushes")
		reject := func(on bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.requests, f.reject = nil, on
		}
		reject(true)
		for i := range n {
			lb.outbox.Add(lastfm.Scrobble{Track: lastfm.Track{Artist: "Art", Title: fmt.Sprint(i)}, Started: a.scrobble.now().Add(-time.Hour)})
		}
		for range flushes {
			a.flushScrobbles()
		}
		if lb.outbox.Len() != n || len(f.all()) > flushes*(maxRejected+1) {
			t.Fatalf("%d of %d plays wait after %d requests in %d deliveries", lb.outbox.Len(), n, len(f.all()), flushes)
		}
		reject(false)
		a.flushScrobbles()
		if want := (n + lastfm.MaxBatch - 1) / lastfm.MaxBatch; lb.outbox.Len() != 0 || len(f.all()) != want {
			t.Fatalf("%d plays wait after %d requests to a working server, want none after %d", lb.outbox.Len(), len(f.all()), want)
		}
	})
}
