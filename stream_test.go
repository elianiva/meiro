package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/playerjs"
	"github.com/elianiva/meiro/youtube"
)

// addStandInNode puts a fake Node.js on PATH whose rewrite of the player
// reverses the n challenge.
func addStandInNode(t testing.TB) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in runtime is a shell script")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1" in --version) echo v24.1.0; exit 0;; esac
cat > /dev/null
printf '%s\n' '{"type":"result","preprocessed_player":"_result.n = n => n.split(\"\").reverse().join(\"\"); _result.sig = s => s;"}'
`
	if err := os.WriteFile(filepath.Join(dir, "node"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

// standInSite serves the player page that addStandInNode's runtime solves.
func standInSite(t testing.TB) *playerjs.Solver {
	t.Helper()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/iframe_api" {
			_, _ = w.Write([]byte(`'\/s\/player\/1a2b3c4d\/www-widgetapi.vflset'`))
			return
		}
		_, _ = w.Write([]byte(`var c={signatureTimestamp:20795};`))
	}))
	t.Cleanup(site.Close)
	return playerjs.New(site.URL)
}

// signedInCookie is a signed-in session's cookie header; SAPISID signs its requests.
const signedInCookie = "SID=s; SAPISID=abc/def"

func TestTracksVisionOSRefusesAreSolvedFromTheTVPlayer(t *testing.T) {
	addStandInNode(t)
	js := standInSite(t)
	tear.Check(t, func(t *tear.T) {
		visionOK, banned, signedIn := tear.Bool().Draw(t, "visionOK"), tear.Bool().Draw(t, "banned"), tear.Bool().Draw(t, "signedIn")
		n := tear.StringMatching(`[A-Za-z0-9_-]{1,16}`).Draw(t, "n")
		var asked, visitorIDs []string
		accountHeaders := false
		httpClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, status := `{"responseContext":{"visitorData":"V"}}`, http.StatusOK
			switch r.URL.Path {
			case "/youtubei/v1/visitor_id":
				visitorIDs = append(visitorIDs, r.URL.Path)
			case "/youtubei/v1/player":
				// A player request as the account carries its cookie and SAPISIDHASH.
				asAccount := r.Header.Get("Cookie") == signedInCookie && strings.HasPrefix(r.Header.Get("Authorization"), "SAPISIDHASH ")
				if r.Header.Get("Cookie") != "" || strings.HasPrefix(r.Header.Get("Authorization"), "SAPISIDHASH ") {
					accountHeaders = true
				}
				data, _ := io.ReadAll(r.Body)
				var name string
				switch {
				case strings.Contains(string(data), `"clientName":"VISIONOS"`):
					name = "VISIONOS"
					body = `{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"mimeType":"audio/webm","bitrate":1,"url":"https://media.test/direct"}]}}`
				case strings.Contains(string(data), `"clientName":"TVHTML5"`) && strings.Contains(string(data), `"signatureTimestamp":20795`):
					name = "TVHTML5"
					if asAccount {
						name = "TVHTML5 as account"
					}
					body = `{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"mimeType":"audio/webm","bitrate":1,"url":"https://media.test/tv?n=` + url.QueryEscape(n) + `"}]}}`
				}
				asked = append(asked, name)
			case "/direct":
				status = http.StatusPartialContent
				if !visionOK {
					status = http.StatusForbidden
				}
			case "/tv":
				status = http.StatusPartialContent
			}
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}
		client := youtube.NewClient(youtube.Options{HTTPClient: httpClient})
		var auth audioAuth
		if signedIn {
			cookieAuth, err := youtube.NewCookieAuth(signedInCookie, youtube.CookieOptions{})
			if err != nil {
				t.Fatal(err)
			}
			auth.set(signedInCookie, youtube.NewClient(youtube.Options{HTTPClient: httpClient, CookieAuth: cookieAuth}))
		}
		var bans anonymousBans
		if banned {
			bans.ban("vid")
		}
		traces := newResolveTraces()
		resolve := resolveAudio(client, js, &auth, &traces, &bans)
		got, _, err := resolve(context.Background(), "vid")
		trace, _ := traces.get("vid")
		reversed := []rune(n)
		slices.Reverse(reversed)
		wantURL, wantSource, wantAsked := "https://media.test/tv?n="+url.QueryEscape(string(reversed)), solvedSource, []string{"TVHTML5"}
		switch {
		case visionOK && !banned:
			wantURL, wantSource, wantAsked = "https://media.test/direct", directSource, []string{"VISIONOS"}
		case !banned:
			wantAsked = []string{"VISIONOS", "TVHTML5"}
		}
		anonURL, anonSource, anonAsked := wantURL, wantSource, wantAsked
		if signedIn {
			wantURL, wantSource, wantAsked = "https://media.test/tv?n="+url.QueryEscape(string(reversed)), solvedSource, []string{"TVHTML5 as account"}
		}
		if err != nil || got != wantURL || trace.Source != wantSource || trace.Signed != signedIn || !slices.Equal(asked, wantAsked) {
			t.Fatalf("visionOK=%t banned=%t signedIn=%t: got %q (%s) %v after asking %v; want %q (%s) after %v", visionOK, banned, signedIn, got, trace.Source, err, asked, wantURL, wantSource, wantAsked)
		}
		if signedIn && len(visitorIDs) > 0 {
			t.Fatalf("a signed-in resolve asked for an anonymous visitor ID %d times", len(visitorIDs))
		}
		if !signedIn {
			return
		}
		// Signing out must return the shared resolver to the anonymous client.
		asked, visitorIDs, accountHeaders = nil, nil, false
		auth.set("", nil)
		got, _, err = resolve(context.Background(), "vid")
		trace, _ = traces.get("vid")
		if err != nil || got != anonURL || trace.Source != anonSource || trace.Signed || accountHeaders || !slices.Equal(asked, anonAsked) || len(visitorIDs) == 0 {
			t.Fatalf("after sign-out: got %q (%s signed=%t) %v after asking %v accountHeaders=%t visitorIDs=%d; want %q (%s) after %v", got, trace.Source, trace.Signed, err, asked, accountHeaders, len(visitorIDs), anonURL, anonSource, anonAsked)
		}
	})
}

func TestAnonymousTracksYouTubeGatesAreRetriedAsTheAccount(t *testing.T) {
	addStandInNode(t)
	js := standInSite(t)
	tear.Check(t, func(t *tear.T) {
		hasAccount := tear.Bool().Draw(t, "hasAccount")
		reason := tear.SampledFrom([]string{"Sign in to confirm you're not a bot", "Sign in to confirm your age"}).Draw(t, "reason")
		var asAccountAsked bool
		httpClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := `{"responseContext":{"visitorData":"V"}}`
			if r.URL.Path == "/youtubei/v1/player" {
				if r.Header.Get("Cookie") == signedInCookie {
					asAccountAsked = true
					body = `{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"mimeType":"audio/webm","bitrate":1,"url":"https://media.test/tv?n=a"}]}}`
				} else {
					body = `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"` + reason + `"}}`
				}
			}
			status := http.StatusOK
			if r.URL.Path == "/tv" {
				status = http.StatusPartialContent
			}
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}
		var auth audioAuth
		if hasAccount {
			cookieAuth, err := youtube.NewCookieAuth(signedInCookie, youtube.CookieOptions{})
			if err != nil {
				t.Fatal(err)
			}
			auth.setAccount(signedInCookie, youtube.NewClient(youtube.Options{HTTPClient: httpClient, CookieAuth: cookieAuth}))
		}
		traces := newResolveTraces()
		var bans anonymousBans
		resolve := resolveAudio(youtube.NewClient(youtube.Options{HTTPClient: httpClient}), js, &auth, &traces, &bans)
		_, _, err := resolve(context.Background(), "vid")
		if hasAccount && (err != nil || !asAccountAsked) {
			t.Fatalf("signed in: got %v, account asked %t; want the account to play the track", err, asAccountAsked)
		}
		if !hasAccount && err == nil {
			t.Fatal("signed out: the gated track resolved")
		}
	})
}

// googlevideo may refuse an anonymous URL at once, or answer the probe for its
// first byte and refuse the player.
func TestATrackRefusedAnonymouslyPlaysAsTheAccount(t *testing.T) {
	for _, signedIn := range []bool{true, false} {
		for _, visionProbes := range []bool{true, false} {
			for _, tvProbes := range []bool{true, false} {
				t.Run(fmt.Sprintf("signedIn=%t/visionProbes=%t/tvProbes=%t", signedIn, visionProbes, tvProbes), func(t *testing.T) {
					tear.Check(t, func(t *tear.T) {
						tone := playbackTone(t, 30)
						a, _ := playbackApp(t)
						addStandInNode(t)
						media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							probes := r.URL.Path == "/vision" && visionProbes || r.URL.Path == "/tv" && tvProbes
							if r.URL.Path != "/account" && (!probes || r.Header.Get("Range") != "bytes=0-0") {
								http.Error(w, "refused", http.StatusForbidden)
								return
							}
							http.ServeFile(w, r, tone)
						}))
						t.Cleanup(media.Close)
						var mu sync.Mutex
						var asAccount int
						httpClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
							if !strings.HasPrefix(r.URL.Path, "/youtubei/") {
								return http.DefaultTransport.RoundTrip(r)
							}
							body := `{"responseContext":{"visitorData":"V"}}`
							if r.URL.Path == "/youtubei/v1/player" {
								data, _ := io.ReadAll(r.Body)
								path := "/tv"
								switch {
								case r.Header.Get("Cookie") == signedInCookie:
									path = "/account"
									mu.Lock()
									asAccount++
									mu.Unlock()
								case strings.Contains(string(data), `"clientName":"VISIONOS"`):
									path = "/vision"
								}
								body = `{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"mimeType":"audio/webm","bitrate":1,"url":"` + media.URL + path + `"}]}}`
							}
							return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
						})}
						if signedIn {
							cookieAuth, err := youtube.NewCookieAuth(signedInCookie, youtube.CookieOptions{})
							if err != nil {
								t.Fatal(err)
							}
							a.audioAuth.setAccount(signedInCookie, youtube.NewClient(youtube.Options{HTTPClient: httpClient, CookieAuth: cookieAuth}))
						}
						a.playerJS = standInSite(t)
						a.streams = audio.NewURLs(resolveAudio(youtube.NewClient(youtube.Options{HTTPClient: httpClient}), a.playerJS, &a.audioAuth, &a.traces, &a.anonymousBans))
						q := tracks("vid")
						a.play(q[0], q)
						waitFor(t, func() bool {
							a.update(a.poll)
							return !a.stream.busy() && (a.playErr.Peek() != "" || a.player.Position() > 0)
						})
						mu.Lock()
						defer mu.Unlock()
						if signedIn && (a.playErr.Peek() != "" || asAccount != 1 || a.recoveries > 1) {
							t.Fatalf("playErr=%q after %d requests as the account and %d recoveries; want the account to play it after one refusal", a.playErr.Peek(), asAccount, a.recoveries)
						}
						if !signedIn && a.playErr.Peek() == "" {
							t.Fatal("signed out: the refused track played")
						}
					})
				})
			}
		}
	}
}

func TestAnOutdatedPlayerIsReplacedOnceWhenYouTubeRefusesIt(t *testing.T) {
	addStandInNode(t)
	tear.Check(t, func(t *tear.T) {
		changed, refused, broke := tear.Bool().Draw(t, "changed"), tear.IntRange(0, 2).Draw(t, "refused"), tear.Bool().Draw(t, "broke")
		dir, err := os.MkdirTemp("", "playerjs")
		if err != nil {
			t.Fatal(err)
		}
		// The version check answers only once release runs.
		var latest atomic.Int32
		hold := make(chan struct{})
		release := sync.OnceFunc(func() { close(hold) })
		var held atomic.Bool
		site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/iframe_api" {
				if held.Load() {
					<-hold
				}
				_, _ = fmt.Fprintf(w, `'\/s\/player\/%08d\/www-widgetapi.vflset'`, latest.Load())
				return
			}
			_, _ = fmt.Fprintf(w, `var c={signatureTimestamp:%s};`, strings.Split(r.URL.Path, "/")[3][3:])
		}))
		defer func() { release(); site.Close(); _ = os.RemoveAll(dir) }()
		const old, next = 20001, 20002
		latest.Store(old)
		before := playerjs.New(site.URL)
		before.UseDir(dir)
		if err := before.Prepare(context.Background()); err != nil {
			t.Fatal(err)
		}
		held.Store(true)
		if changed {
			latest.Store(next)
		}

		var asked []int
		httpClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, status := `{}`, http.StatusOK
			switch r.URL.Path {
			case "/youtubei/v1/player":
				data, _ := io.ReadAll(r.Body)
				sts := old
				if strings.Contains(string(data), strconv.Itoa(next)) {
					sts = next
				}
				asked = append(asked, sts)
				body = `{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"mimeType":"audio/webm","bitrate":1,"url":"https://media.test/tv?n=a"}]}}`
				if len(asked) <= refused {
					body = `{"playabilityStatus":{"status":"UNPLAYABLE"}}`
					release()
				}
			case "/tv":
				status = http.StatusPartialContent
			}
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}
		cookieAuth, err := youtube.NewCookieAuth(signedInCookie, youtube.CookieOptions{})
		if err != nil {
			t.Fatal(err)
		}
		a := &app{playerJS: playerjs.New(site.URL), traces: newResolveTraces()}
		a.playerJS.UseDir(dir)
		a.audioAuth.set(signedInCookie, youtube.NewClient(youtube.Options{HTTPClient: httpClient, CookieAuth: cookieAuth}))
		resolve := resolveAudio(youtube.NewClient(youtube.Options{HTTPClient: httpClient}), a.playerJS, &a.audioAuth, &a.traces, &a.anonymousBans)
		_, _, err = resolve(context.Background(), "vid")

		wantAsked := []int{old}
		if refused > 0 && changed {
			wantAsked = append(wantAsked, next)
		}
		if plays := refused < len(wantAsked); plays != (err == nil) || !slices.Equal(asked, wantAsked) {
			t.Fatalf("changed=%t refused=%d: asked with players %v, %v; want %v", changed, refused, asked, err, wantAsked)
		}
		if refused == 0 && broke {
			a.doubtPlayer("vid")
			release()
			if changed {
				wantAsked = append(wantAsked, next)
			} else {
				wantAsked = append(wantAsked, old)
			}
			if _, _, err := resolve(context.Background(), "vid"); err != nil || !slices.Equal(asked, wantAsked) {
				t.Fatalf("changed=%t: after the stream broke off, asked with players %v, %v; want %v", changed, asked, err, wantAsked)
			}
		}
		release()
		if err := a.playerJS.Prepare(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
}
