package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/elianiva/meiro/internal/playerjs"
	"github.com/elianiva/meiro/youtube"
)

type streamRoundTrip func(*http.Request) (*http.Response, error)

func (f streamRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// addStandInNode puts a fake Node.js on PATH whose rewrite of the player
// reverses the n challenge.
func addStandInNode(t *testing.T) {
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

func TestTracksVisionOSRefusesAreSolvedFromTheTVPlayer(t *testing.T) {
	addStandInNode(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/iframe_api" {
			_, _ = w.Write([]byte(`'\/s\/player\/1a2b3c4d\/www-widgetapi.vflset'`))
			return
		}
		_, _ = w.Write([]byte(`var c={signatureTimestamp:20795};`))
	}))
	t.Cleanup(site.Close)
	js := playerjs.New(site.URL)
	rapid.Check(t, func(t *rapid.T) {
		visionOK, banned := rapid.Bool().Draw(t, "visionOK"), rapid.Bool().Draw(t, "banned")
		n := rapid.StringMatching(`[A-Za-z0-9_-]{1,16}`).Draw(t, "n")
		var asked []string
		client := youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: streamRoundTrip(func(r *http.Request) (*http.Response, error) {
			body, status := `{"responseContext":{"visitorData":"V"}}`, http.StatusOK
			switch r.URL.Path {
			case "/youtubei/v1/player":
				data, _ := io.ReadAll(r.Body)
				var name string
				switch {
				case strings.Contains(string(data), `"clientName":"VISIONOS"`):
					name = "VISIONOS"
					body = `{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"mimeType":"audio/webm","bitrate":1,"url":"https://media.test/direct"}]}}`
				case strings.Contains(string(data), `"clientName":"TVHTML5"`) && strings.Contains(string(data), `"signatureTimestamp":20795`):
					name = "TVHTML5"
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
		})}})
		var bans visionOSBans
		if banned {
			bans.ban("vid")
		}
		var traces resolveTraces
		got, _, err := resolveAudio(client, js, &audioAuth{}, &traces, &bans)(context.Background(), "vid")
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
		if err != nil || got != wantURL || trace.Source != wantSource || !slices.Equal(asked, wantAsked) {
			t.Fatalf("visionOK=%t banned=%t: got %q (%s) %v after asking %v; want %q (%s) after %v", visionOK, banned, got, trace.Source, err, asked, wantURL, wantSource, wantAsked)
		}
	})
}
