package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/lastfm"
	"github.com/elianiva/meiro/internal/secretfile"
	"github.com/elianiva/meiro/youtube"
)

type fakeScrobbler struct {
	mu        sync.Mutex
	calls     []url.Values
	reply     func(url.Values) (status int, body string)
	approvals int
}

func (f *fakeScrobbler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(body))
	f.mu.Lock()
	f.calls = append(f.calls, form)
	status, reply := http.StatusOK, `{}`
	switch method := form.Get("method"); {
	case f.reply != nil:
		status, reply = f.reply(form)
	case method == "auth.getToken":
		reply = `{"token":"TOKEN"}`
	case method == "auth.getSession" && f.approvals > 0:
		f.approvals--
		status, reply = http.StatusForbidden, `{"error":14,"message":"Unauthorized Token"}`
	case method == "auth.getSession":
		reply = `{"session":{"name":"neo","key":"SESSION-KEY"}}`
	}
	f.mu.Unlock()
	w.WriteHeader(status)
	_, _ = w.Write([]byte(reply))
}

func (f *fakeScrobbler) called(method string) []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(f.calls), func(c url.Values) bool { return c.Get("method") != method })
}

func scrobbleApp(t testing.TB) (*app, *fakeScrobbler, string) {
	a, _ := playbackApp(t)
	f := &fakeScrobbler{}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	a.scrobble.client = &lastfm.Client{Key: "key", Secret: "secret", Root: server.URL}
	a.openScrobbler(lastFMSession(dir), filepath.Join(dir, "pending.json"))
	a.settings.LastFMUser, a.scrobble.session = "neo", "SK"
	a.scrobble.now = func() time.Time { return time.Date(2026, 3, 1, 12, 10, 0, 0, time.UTC) }
	a.saver.Path = filepath.Join(dir, "settings.json")
	t.Cleanup(a.scrobble.outbox.Wait)
	return a, f, dir
}

func song(id string) youtube.MusicItem {
	return youtube.MusicItem{VideoID: id, Title: "Song " + id, Artist: "Artist " + id, Album: "Album " + id, Duration: "3:00"}
}

func listenTo(a *app, total time.Duration) {
	start := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	for i := 1; i <= int(total/2/(250*time.Millisecond))+8; i++ {
		d := time.Duration(i) * 250 * time.Millisecond
		a.observe(start.Add(d), d, total)
	}
}

func TestScrobblerFollowsItsModel(t *testing.T) {
	var lbEvents atomic.Int32
	lbServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lbEvents.Add(1)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	t.Cleanup(lbServer.Close)

	tear.Check(t, func(rt *tear.T) {
		a, f, dir := scrobbleApp(t)
		a.saver.Path = ""
		a.settings.LastFMUser, a.scrobble.session = "", ""
		a.openListenBrainz(secretfile.File{Path: filepath.Join(dir, "lb-token"), Keychain: secretfile.NoKeychain{}, Name: "lb"}, filepath.Join(dir, "lb-pending.json"), "test")
		rt.Cleanup(a.scrobble.lb.outbox.Wait)
		lbEvents.Store(0)
		var lf, lbOn, live, hasTrack, confirmed, scrobbled, skip, chosen bool
		track, started := youtube.MusicItem{}, time.Time{}
		var total, pos, listened time.Duration
		now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
		credits, lfPlays, lbWant, lfNowWant := map[string][2]string{}, []lastfm.Scrobble(nil), 0, 0
		actions := map[string]func(*tear.T){
			"start": func(rt *tear.T) {
				id := tear.SampledFrom([]string{"a", "b", "c", "u"}).Draw(rt, "id")
				item := youtube.MusicItem{VideoID: id, Title: "Song " + id, Artist: credits[id][0], Album: credits[id][1]}
				if id != "u" {
					item.Artist, item.Album = "Artist "+id, "Album "+id
				}
				automatic := tear.Bool().Draw(rt, "automatic")
				a.current.Set(item)
				a.beginListen(item, automatic)
				track, hasTrack, live, chosen = item, true, lf || lbOn, !automatic
				total = tear.SampledFrom([]time.Duration{30 * time.Second, 3 * time.Minute, 6 * time.Minute}).Draw(rt, "total")
				pos, listened, confirmed, scrobbled, skip, started = 0, 0, false, false, false, time.Time{}
			},
			"listen": func(rt *tear.T) {
				for left := time.Duration(tear.IntRange(1, 120).Draw(rt, "seconds")) * time.Second; left > 0 && hasTrack && pos < total; {
					step := min(2*time.Second, left, total-pos)
					now, pos, left = now.Add(2*time.Second), pos+step, left-step
					a.observe(now, pos, total)
					if !live {
						continue
					}
					if started.IsZero() {
						started = now
					} else if !skip {
						listened += step
					}
					skip = false
					if track.Artist == "" || track.Title == "" {
						continue
					}
					if !confirmed {
						confirmed = true
						if lf {
							lfNowWant++
						}
						if lbOn {
							lbWant++
						}
						continue
					}
					if scrobbled {
						break
					}
					if total > 30*time.Second && listened >= min(total/2, 4*time.Minute) {
						scrobbled = true
						if lf {
							lfPlays = append(lfPlays, lastfm.Scrobble{Track: lastfm.Track{Artist: track.Artist, Title: track.Title, Album: track.Album, Duration: total}, Started: time.Unix(started.Unix(), 0).UTC(), Chosen: chosen})
						}
						if lbOn {
							lbWant++
						}
					}
				}
			},
			"pause": func(rt *tear.T) {
				now, skip = now.Add(time.Duration(tear.IntRange(5, 60).Draw(rt, "pause"))*time.Second), true
			},
			"seek": func(rt *tear.T) {
				at := time.Duration(tear.IntRange(0, int(total/time.Second)).Draw(rt, "at")) * time.Second
				a.seek(at)
				pos, skip = at, true
			},
			"end": func(rt *tear.T) { a.trackEnded(); hasTrack, live = false, false },
			"name-artist": func(rt *tear.T) {
				artist := tear.SampledFrom([]string{"Nova", "Aurora", "Yorushika"}).Draw(rt, "artist")
				album := "Learned " + artist
				a.learnCredits(youtube.MusicItem{VideoID: track.VideoID, Title: track.Title, Artist: artist, Album: album})
				if lf || lbOn {
					credits[track.VideoID] = [2]string{artist, album}
				}
				if live && (track.Artist == "" || track.Title == "") {
					track.Artist, track.Album = artist, album
				}
			},
		}
		toggle := func(on *bool, connect, disconnect func()) {
			do := connect
			if *on {
				do = disconnect
			}
			do()
			*on = !*on
			live = live && (lf || lbOn)
		}
		connectLF := func() { a.finishConnect(lastfm.Session{Name: "neo", Key: "SK"}) }
		connectLB := func() { a.finishListenBrainzConnect(lbServer.URL, "TOK", "neo") }
		actions["toggle-lastfm"] = func(*tear.T) { toggle(&lf, connectLF, a.disconnectLastFM) }
		actions["toggle-listenbrainz"] = func(*tear.T) { toggle(&lbOn, connectLB, a.disconnectListenBrainz) }
		actions[""] = func(rt *tear.T) {
			must(rt, lf == (a.settings.LastFMUser != "") && lbOn == (a.settings.ListenBrainzUser != ""), "the accounts diverged from the model")
			l, want := a.scrobble.listen, lastfm.Track{Artist: strings.TrimSpace(track.Artist), Title: strings.TrimSpace(track.Title), Album: strings.TrimSpace(track.Album)}
			must(rt, !hasTrack || !live || (l != nil && l.Track == want && l.Chosen == chosen), "listen = %+v, want %+v chosen %t", l, want, chosen)
			must(rt, a.scrobble.outbox.Len() == 0 && a.scrobble.lb.outbox.Len() == 0, "plays are still pending")
			must(rt, len(f.called("track.updateNowPlaying")) == lfNowWant, "now playing %d, want %d", len(f.called("track.updateNowPlaying")), lfNowWant)
			plays := f.called("track.scrobble")
			must(rt, len(plays) == len(lfPlays), "%d scrobbles, want %d", len(plays), len(lfPlays))
			if n := len(lfPlays); n > 0 {
				call, want, chosenByUser := plays[n-1], lfPlays[n-1], "0"
				if want.Chosen {
					chosenByUser = "1"
				}
				ts, _ := strconv.ParseInt(call.Get("timestamp[0]"), 10, 64)
				must(rt, call.Get("artist[0]") == want.Artist && call.Get("track[0]") == want.Title && call.Get("album[0]") == want.Album && call.Get("duration[0]") == strconv.Itoa(int(want.Duration/time.Second)) && call.Get("chosenByUser[0]") == chosenByUser && time.Unix(ts, 0).UTC().Equal(want.Started), "scrobble = %v, want %+v", call, want)
			}
			must(rt, int(lbEvents.Load()) == lbWant, "listenbrainz got %d requests, want %d", lbEvents.Load(), lbWant)
		}
		rt.Repeat(actions)
	})
}

func TestChosenByUserFollowsWhoChoseTheTrack(t *testing.T) {
	tear.Check(t, func(rt *tear.T) {
		ids := tear.SliceOfNDistinct(tear.IntRange(0, 50), 8, 8, func(i int) int { return i }).Draw(rt, "ids")
		id := func(i int) string { return "id" + strconv.Itoa(ids[i]) }
		a, _, _ := scrobbleApp(t)
		deferredRunner(a)
		check := func(what, want string, chosen bool) {
			must(rt, a.current.Peek().VideoID == want && a.scrobble.listen.Chosen == chosen, "%s: current %s, chosen %t, want %s chosen %t", what, a.current.Peek().VideoID, a.scrobble.listen.Chosen, want, chosen)
		}
		step := func(move func(), what, want string, chosen bool) { move(); check(what, want, chosen) }
		q := []youtube.MusicItem{song(id(0)), song(id(1)), song(id(2)), song(id(3))}
		a.play(q[1], q)
		check("picked", id(1), true)
		step(a.advance, "next", id(2), false)
		a.enqueue(song(id(4)), false)
		step(a.advance, "after queued", id(3), false)
		step(a.advance, "queued by listener", id(4), true)
		step(a.previous, "previous", id(3), true)
		a.play(q[0], q[:1])
		a.enqueue(song(id(5)), false)
		a.play(song(id(0)), []youtube.MusicItem{song(id(0)), song(id(5))})
		step(a.advance, "old queue mark", id(5), false)
		a.settings.AutoPlay = true
		a.play(song(id(0)), []youtube.MusicItem{song(id(0))})
		a.queue.appendGenerated([]youtube.MusicItem{song(id(6))})
		step(a.advance, "recommendation", id(6), false)
		a.repeat.Set(repeatTrack)
		a.play(song(id(0)), []youtube.MusicItem{song(id(0))})
		step(a.trackEnded, "repeating track", id(0), false)
	})
}

func TestArtistsAreLookedUpAndRemembered(t *testing.T) {
	tear.Check(t, func(rt *tear.T) {
		id := "v" + strconv.Itoa(tear.IntRange(0, 99).Draw(rt, "id"))
		artist, album := tear.StringMatching(`[A-Za-z]{3,10}`).Draw(rt, "artist"), tear.StringMatching(`[A-Za-z]{3,10}`).Draw(rt, "album")
		byline := `{"text":"` + artist + `","navigationEndpoint":{"browseEndpoint":{"browseId":"UCx"}}},{"text":" • "},{"text":"` + album + `","navigationEndpoint":{"browseEndpoint":{"browseId":"MPREx"}}}`
		var asked atomic.Int32
		panel := `{"contents":{"playlistPanelRenderer":{"contents":[{"playlistPanelVideoRenderer":{"videoId":"` + id + `","title":{"runs":[{"text":"From the panel"}]},"longBylineText":{"runs":[` + byline + `]}}}]}}}`
		serve := func(r *http.Request) (*http.Response, error) {
			asked.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(panel)), Request: r}, nil
		}
		client := youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: roundTripFunc(serve)}})
		a, f, _ := scrobbleApp(t)
		a.account.public = client
		bare := youtube.MusicItem{VideoID: id, Title: "Searched song", Subtitle: "Song"}
		a.current.Set(bare)
		a.beginListen(bare, false)
		a.beginListen(bare, false)
		listenTo(a, 3*time.Minute)
		calls := f.called("track.scrobble")
		must(rt, len(calls) == 1 && calls[0].Get("artist[0]") == artist && calls[0].Get("track[0]") == "Searched song" && calls[0].Get("album[0]") == album && len(f.called("track.updateNowPlaying")) == 1, "scrobbles = %v, want artist %q album %q sent once", calls, artist, album)
		must(rt, asked.Load() == 1, "%d requests for one track, want 1", asked.Load())
	})
}

func TestScrobbledFailuresKeepDropOrAskToReconnect(t *testing.T) {
	tear.Check(t, func(rt *tear.T) {
		id := "f" + strconv.Itoa(tear.IntRange(0, 99).Draw(rt, "id"))
		a, f, dir := scrobbleApp(t)
		offline, refused := `{"error":11,"message":"offline"}`, `{"error":9,"message":"Invalid session key"}`
		switch kind := tear.SampledFrom([]string{"transient", "refused", "permanent"}).Draw(rt, "kind"); kind {
		case "transient":
			automatic := tear.Bool().Draw(rt, "automatic")
			f.reply = func(url.Values) (int, string) { return http.StatusServiceUnavailable, offline }
			a.beginListen(song(id), automatic)
			listenTo(a, 3*time.Minute)
			must(rt, len(f.called("track.scrobble")) == flushAttempts && a.scrobble.outbox.Len() == 1 && !a.scrobble.reconnect, "transient failure: %d attempts, pending %d, reconnect %t", len(f.called("track.scrobble")), a.scrobble.outbox.Len(), a.scrobble.reconnect)
			a.scrobble.outbox.Wait()
			b, f2, _ := scrobbleApp(t)
			b.openScrobbler(lastFMSession(dir), filepath.Join(dir, "pending.json"))
			rt.Cleanup(b.scrobble.outbox.Wait)
			b.flushScrobbles()
			calls, wantChosen := f2.called("track.scrobble"), "1"
			if automatic {
				wantChosen = "0"
			}
			must(rt, len(calls) == 1 && calls[0].Get("track[0]") == "Song "+id && calls[0].Get("chosenByUser[0]") == wantChosen && calls[0].Get("timestamp[0]") == strconv.FormatInt(time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC).Unix(), 10) && b.scrobble.outbox.Len() == 0, "retry = %v, want the play with its original timestamp and choice", calls)
		case "refused":
			f.reply = func(url.Values) (int, string) { return http.StatusForbidden, refused }
			a.beginListen(song(id), false)
			listenTo(a, 3*time.Minute)
			before := len(f.called("track.scrobble")) + len(f.called("track.updateNowPlaying"))
			a.flushScrobbles()
			a.beginListen(song(id+"x"), false)
			must(rt, a.scrobble.reconnect && a.scrobble.outbox.Len() == 1 && len(f.called("track.scrobble"))+len(f.called("track.updateNowPlaying")) == before, "refused session: reconnect %t, pending %d", a.scrobble.reconnect, a.scrobble.outbox.Len())
			a.router.Push("/settings")
			tt := newTester(t, a.view, 1000, 4400)
			tt.Frame()
			must(rt, tt.HasText("Connect again"), "settings do not ask to reconnect: %q", tt.Texts())
		case "permanent":
			n := tear.IntRange(2, 5).Draw(rt, "n")
			bad, titles := tear.IntRange(0, n-1).Draw(rt, "bad"), tear.SliceOfNDistinct(tear.StringMatching(`Song [0-9]{3}`), n, n, func(s string) string { return s }).Draw(rt, "titles")
			delivered, mu := []string(nil), &sync.Mutex{}
			f.reply = func(form url.Values) (int, string) {
				mu.Lock()
				defer mu.Unlock()
				if strings.Contains(form.Encode(), url.QueryEscape(titles[bad])) {
					return http.StatusBadRequest, `{"error":6,"message":"Invalid parameters"}`
				}
				for i := 0; ; i++ {
					title := form.Get("track[" + strconv.Itoa(i) + "]")
					if title == "" {
						break
					}
					delivered = append(delivered, title)
				}
				return http.StatusOK, `{}`
			}
			for _, title := range titles {
				a.scrobble.outbox.Add(lastfm.Scrobble{Track: lastfm.Track{Artist: "Art", Title: title}, Started: a.scrobble.now().Add(-time.Hour)})
			}
			a.flushScrobbles()
			// Only a later play that arrives shows that the bad one is at fault.
			left := 0
			if bad == n-1 {
				left = 1
			}
			must(rt, a.scrobble.outbox.Len() == left, "bad play %d of %d: pending %d, want %d", bad+1, n, a.scrobble.outbox.Len(), left)
			a.scrobble.outbox.Add(lastfm.Scrobble{Track: lastfm.Track{Artist: "Art", Title: "Later"}, Started: a.scrobble.now()})
			a.flushScrobbles()
			mu.Lock()
			defer mu.Unlock()
			wantGood := append(slices.Delete(slices.Clone(titles), bad, bad+1), "Later")
			must(rt, a.scrobble.outbox.Len() == 0 && slices.Equal(delivered, wantGood), "permanent rejection: pending %d, delivered %v, want %v", a.scrobble.outbox.Len(), delivered, wantGood)
		}
	})
}

func TestConnectingPausingAndDisconnectingInSettings(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a, f, _ := scrobbleApp(t)
		a.settings.LastFMUser, a.scrobble.session = "", ""
		f.approvals = 2
		var opened []string
		a.openURL = func(link string) error { opened = append(opened, link); return nil }
		a.router.Push("/settings")
		tt := newTester(t, a.view, 1000, 4400)
		tt.Frame()
		must(t, len(f.called("auth.getToken"))+len(f.called("auth.getSession"))+len(f.called("track.scrobble"))+len(f.called("track.updateNowPlaying")) == 0, "Last.fm was called before the user asked")
		click := func(label string) { err := tt.Click(label); must(t, err == nil, "click %q: %v", label, err) }
		click("Connect Last.fm")
		tt.Frame()
		must(t, len(opened) == 1 && opened[0] == "https://www.last.fm/api/auth/?api_key=key&token=TOKEN", "opened %v", opened)
		must(t, a.settings.LastFMUser == "neo" && a.scrobble.session == "SESSION-KEY" && a.scrobbling() && len(f.called("auth.getSession")) == 3, "connecting: user %q, session %q, %d getSession calls", a.settings.LastFMUser, a.scrobble.session, len(f.called("auth.getSession")))
		key, err := a.scrobble.store.Load(context.Background())
		must(t, err == nil && key == "SESSION-KEY", "saved session = %q, %v", key, err)
		a.saver.Wait()
		data, err := os.ReadFile(a.saver.Path)
		must(t, err == nil, "read settings: %v", err)
		must(t, !strings.Contains(string(data), "SESSION-KEY") && strings.Contains(string(data), `"lastfmUser": "neo"`), "settings file holds %s: the account's name belongs there, the key does not", data)
		tt.Frame()
		must(t, tt.HasText("Connected as neo"), "settings do not show the connection: %q", tt.Texts())
		click("Scrobble to Last.fm")
		must(t, a.settings.LastFMPaused && !a.scrobbling() && a.settings.LastFMUser == "neo" && a.scrobble.session != "", "the switch did not pause scrobbling or disconnected")
		click("Scrobble to Last.fm")
		must(t, !a.settings.LastFMPaused && a.scrobbling(), "the switch did not resume scrobbling")
		a.scrobble.outbox.Add(lastfm.Scrobble{Track: lastfm.Track{Artist: "A", Title: "T"}, Started: time.Now()})
		click("Disconnect")
		must(t, a.settings.LastFMUser == "" && a.scrobble.session == "" && a.scrobble.outbox.Len() == 0, "after disconnecting: user %q, session %q, pending %d", a.settings.LastFMUser, a.scrobble.session, a.scrobble.outbox.Len())
		_, err = a.scrobble.store.Load(context.Background())
		must(t, errors.Is(err, secretfile.ErrNotSaved), "the session key is still saved: %v", err)
		a.beginListen(song("a"), false)
		listenTo(a, 3*time.Minute)
		must(t, len(f.called("track.scrobble")) == 0, "a play was sent after disconnecting")
		tt.Frame()
		must(t, tt.HasText("Connect Last.fm"), "settings do not offer to connect again: %q", tt.Texts())

		b, _ := tonesApp(t, 5)
		b.scrobble.client = &lastfm.Client{Key: "key", Secret: "secret", Root: a.scrobble.client.Root}
		dir := t.TempDir()
		b.openScrobbler(lastFMSession(dir), filepath.Join(dir, "pending.json"))
		b.play(song("a"), []youtube.MusicItem{song("a")})
		pollUntil(t, b, "playback", b.player.Playing)
		b.finishConnect(lastfm.Session{Name: "neo", Key: "SK"})
		pollUntil(t, b, "now playing", func() bool { return len(f.called("track.updateNowPlaying")) > 0 })
		now := f.called("track.updateNowPlaying")[0]
		must(t, now.Get("artist") == "Artist a" && now.Get("track") == "Song a" && now.Get("album") == "Album a" && now.Get("sk") == "SK", "now playing %v", now)
	})
}

func TestConnectingCanBeCancelled(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a, f, _ := scrobbleApp(t)
		a.settings.LastFMUser, a.scrobble.session = "", ""
		f.approvals = 1 << 30
		gate, returned := make(chan struct{}), make(chan struct{})
		a.sleep = func(ctx context.Context, _ time.Duration) error { <-gate; return ctx.Err() }
		var mu sync.Mutex
		var done []chan struct{}
		a.run = func(work func()) {
			d := make(chan struct{})
			mu.Lock()
			done = append(done, d)
			mu.Unlock()
			go func() { defer close(d); <-returned; work() }()
		}
		a.openURL = func(string) error { return nil }
		a.connectLastFM()
		close(returned)
		waitFor(t, func() bool { return len(f.called("auth.getSession")) > 0 })
		// Updates run inline here, so the token step starts only once connectLastFM
		// has returned, and finishes before the test changes the same state from
		// its own goroutine.
		<-done[0]
		a.cancelLastFMConnect()
		close(gate)
		mu.Lock()
		pending := slices.Clone(done)
		mu.Unlock()
		for _, d := range pending {
			<-d
		}
		must(t, !a.scrobble.connect.busy() && a.settings.LastFMUser == "", "cancelling left the connection going")

		noKey := newTestApp(t)
		noKey.router.Push("/settings")
		tt := newTester(t, noKey.view, 1000, 4400)
		tt.Frame()
		must(t, tt.HasText("has no Last.fm application key"), "settings do not say why: %q", tt.Texts())
		noKey.connectLastFM()
		must(t, !noKey.scrobble.connect.busy(), "connecting started without a key")
	})
}
