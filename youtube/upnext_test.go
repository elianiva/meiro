package youtube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestGetUpNextBuildsQueueAndAutomixPayloads(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		suffix := tear.StringMatching(`[A-Za-z0-9]{1,6}`).Draw(t, "suffix")
		video := "vid-" + suffix
		playlistID := "PL" + suffix
		if tear.Bool().Draw(t, "lone") {
			playlistID = ""
		}
		idx, hasIndex := tear.IntRange(0, 10).Draw(t, "idx"), tear.Bool().Draw(t, "hasIndex")
		var index *int
		if hasIndex {
			index = &idx
		}
		continuation := ""
		if tear.Bool().Draw(t, "more") {
			continuation = "cont-" + suffix
		}
		mode := tear.SampledFrom([]string{"empty", "automix"}).Draw(t, "mode")
		automixID, params, queueID := "RDauto"+suffix, "p"+suffix, "RDqueue"+suffix
		bodies := map[string][2]string{"empty": {`{}`, `{}`}, "automix": {fmt.Sprintf(`{"contents":{"automixPreviewVideoRenderer":{"content":{"automixPlaylistVideoRenderer":{"navigationEndpoint":{"watchPlaylistEndpoint":{"playlistId":%q,"params":%q}}}}}}}`, automixID, params), fmt.Sprintf(`{"contents":{"playlistPanelRenderer":{"playlistId":%q,"contents":[]}}}`, queueID)}}[mode]
		var payloads []map[string]any
		client := NewClient(Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			payloads = append(payloads, p)
			body := map[int]string{0: bodies[0], 1: bodies[1]}[len(payloads)-1]
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		result, err := client.GetUpNext(context.Background(), UpNextOptions{VideoID: video, PlaylistID: playlistID, PlaylistIndex: index, Continuation: continuation})
		wantSecond := mode == "automix" && continuation == ""
		wantPlaylist := playlistID
		if playlistID == "" {
			wantPlaylist = "RDAMVM" + video
		}
		var wantIndex any
		if hasIndex {
			wantIndex = float64(idx)
		}
		wantPayloads := 1
		wantQueueID := ""
		if wantSecond {
			wantPayloads, wantQueueID = 2, queueID
		}
		var wantContinuation any
		if continuation != "" {
			wantContinuation = continuation
		}
		if err != nil || len(payloads) != wantPayloads || payloads[0]["videoId"] != video || payloads[0]["playlistId"] != wantPlaylist || payloads[0]["playlistIndex"] != wantIndex || payloads[0]["continuation"] != wantContinuation || result.QueuePlaylistID != wantQueueID {
			t.Fatalf("mode=%s err=%v payloads=%#v result=%+v", mode, err, payloads, result)
		}
		if wantSecond && (payloads[1]["videoId"] != video || payloads[1]["playlistId"] != automixID || payloads[1]["params"] != params) {
			t.Fatalf("automix payload = %#v", payloads[1])
		}
	})
}

func TestPlaybackPingsCarryTheirNonceAndIntervals(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		auth, _ := NewCookieAuth("SAPISID=test", CookieOptions{})
		suffix := tear.StringMatching(`[A-Za-z0-9]{1,6}`).Draw(t, "suffix")
		video := "vid-" + suffix
		posSec := tear.IntRange(0, 1800).Draw(t, "pos")
		durSec := tear.IntRange(posSec+1, 3601).Draw(t, "dur")
		from := tear.IntRange(posSec, durSec).Draw(t, "from")
		to := tear.IntRange(from, durSec).Draw(t, "to")
		to2 := tear.IntRange(to, durSec).Draw(t, "to2")
		state := tear.SampledFrom([]string{"playing", "paused"}).Draw(t, "state")
		sec := func(n int) string { return fmt.Sprintf("%d.000", n) }
		position, duration := time.Duration(posSec)*time.Second, time.Duration(durSec)*time.Second
		ei, vm, of, plid := "ei-"+suffix, "vm-"+suffix, "of-"+suffix, "pl-"+suffix
		tracking := fmt.Sprintf(`{"playbackTracking":{"videostatsPlaybackUrl":{"baseUrl":%q},"videostatsWatchtimeUrl":{"baseUrl":%q}}}`, "https://s.youtube.com/api/stats/playback?docid="+video+"&ei="+ei+"&vm="+vm+"&of="+of+"&plid="+plid, "https://s.youtube.com/api/stats/watchtime?docid="+video+"&ei="+ei+"&vm="+vm+"&of="+of+"&plid="+plid)
		reqs := map[string][]*http.Request{}
		client := NewClient(Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			isGet := r.Method == http.MethodGet
			body, key := tracking, "post"
			if isGet {
				body, key = "", r.URL.Path
			}
			reqs[key] = append(reqs[key], r)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		reportErr := []error{client.ReportPlayback(context.Background(), video), NewClient(Options{}).ReportPlayback(context.Background(), video)}
		session, err := client.BeginEpisodePlayback(context.Background(), video, position, duration)
		reportErr = append(reportErr, err, session.ReportWatchtime(context.Background(), time.Duration(from)*time.Second, time.Duration(to)*time.Second, duration, state, false), session.ReportWatchtime(context.Background(), time.Duration(to)*time.Second, time.Duration(to2)*time.Second, duration, "paused", true))
		for _, err := range reportErr {
			if err != nil {
				t.Fatal(err)
			}
		}
		playbacks, watchtimes := reqs["/api/stats/playback"], reqs["/api/stats/watchtime"]
		if len(playbacks) != 2 || len(watchtimes) != 2 {
			t.Fatalf("tracking requests: playback=%d watchtime=%d", len(playbacks), len(watchtimes))
		}
		q := playbacks[0].URL.Query()
		if q.Get("docid") != video || q.Get("ver") != "2" || q.Get("c") != "WEB_REMIX" || q.Get("state") != "" || len(q.Get("cpn")) != 16 || playbacks[0].Header.Get("Cookie") == "" {
			t.Fatalf("simple ping %s cookie %q", playbacks[0].URL, playbacks[0].Header.Get("Cookie"))
		}
		heartbeat, stopped := watchtimes[0], watchtimes[1]
		cpn := playbacks[1].URL.Query().Get("cpn")
		if len(cpn) != 16 || playbacks[1].URL.Query().Get("cmt") != sec(posSec) || playbacks[1].URL.Query().Get("len") != sec(durSec) {
			t.Fatalf("playback query = %v", playbacks[1].URL.Query())
		}
		shared := map[string]string{"docid": video, "ei": ei, "vm": vm, "of": of, "plid": plid, "cpn": cpn}
		for _, req := range []*http.Request{playbacks[1], heartbeat, stopped} {
			q := req.URL.Query()
			for key, want := range shared {
				if q.Get(key) != want || req.Header.Get("Cookie") == "" {
					t.Fatalf("tracking request %s = %v, want %s=%q", req.URL, q, key, want)
				}
			}
		}
		if q := heartbeat.URL.Query(); q.Get("st") != sec(from) || q.Get("et") != sec(to) || q.Get("cmt") != sec(to) || q.Get("state") != state || q.Get("final") != "" {
			t.Fatalf("heartbeat query = %v", q)
		}
		if q := stopped.URL.Query(); q.Get("st") != sec(to) || q.Get("et") != sec(to2) || q.Get("cmt") != sec(to2) || q.Get("state") != "paused" || q.Get("final") != "1" {
			t.Fatalf("final query = %v", q)
		}
	})
}
