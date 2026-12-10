package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/artwork"
	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/history"
	"github.com/elianiva/meiro/internal/offline"
	"github.com/elianiva/meiro/internal/playstate"
	"github.com/elianiva/meiro/systemmedia"
	"github.com/elianiva/meiro/youtube"
)

type resolved struct {
	mu   sync.Mutex
	ids  []string
	err  map[string]error
	file string
	url  func(videoID string, n int) (string, error)
}

func (r *resolved) resolve(_ context.Context, videoID string) (string, time.Duration, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, videoID)
	if err := r.err[videoID]; err != nil {
		return "", 0, err
	}
	if r.url != nil {
		n := 0
		for _, id := range r.ids {
			if id == videoID {
				n++
			}
		}
		url, err := r.url(videoID, n)
		return url, 3 * time.Minute, err
	}
	if r.file != "" {
		return r.file, 3 * time.Second, nil
	}
	return "/nonexistent/" + videoID + ".m4a", 3 * time.Minute, nil
}

func (r *resolved) count(videoID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, id := range r.ids {
		if id == videoID {
			n++
		}
	}
	return n
}

func (r *resolved) asked(videoID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range r.ids {
		if id == videoID {
			return true
		}
	}
	return false
}

func playbackApp(t *testing.T) (*app, *resolved) {
	t.Helper()
	a := newTestApp(t)
	a.settings.AutoPlay = false
	r := &resolved{err: map[string]error{}}
	a.streams = audio.NewURLs(r.resolve)
	a.replaceAudioCache(nil)
	t.Cleanup(a.player.Stop)
	return a, r
}

func tracks(ids ...string) []youtube.MusicItem {
	items := make([]youtube.MusicItem, len(ids))
	for i, id := range ids {
		items[i] = youtube.MusicItem{VideoID: id, Title: "Track " + id}
	}
	return items
}

func ids(items []youtube.MusicItem) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.VideoID
	}
	return out
}

func TestQueueAdvancesPreviousAndStops(t *testing.T) {
	a, r := playbackApp(t)
	q := tracks("a", "b", "c")
	a.play(q[0], q)

	a.trackEnded()
	if a.current.Peek().VideoID != "b" || !r.asked("b") {
		t.Fatalf("after one track current=%q", a.current.Peek().VideoID)
	}
	a.trackEnded()
	a.previous()
	if a.current.Peek().VideoID != "b" || a.queue.index() != 1 {
		t.Fatalf("previous left index %d on %q", a.queue.index(), a.current.Peek().VideoID)
	}
	a.trackEnded()
	if a.current.Peek().VideoID != "c" {
		t.Fatalf("current = %q", a.current.Peek().VideoID)
	}
	a.trackEnded()
	if a.current.Peek().VideoID != "c" || a.loading() {
		t.Errorf("the queue end: current=%q loading=%v", a.current.Peek().VideoID, a.loading())
	}
}

type shownNotices struct {
	front     bool
	shown     []string
	covers    int
	dismissed int
}

func (n *shownNotices) appActive() bool { return n.front }

func (n *shownNotices) notify(item youtube.MusicItem, icon []byte) {
	n.shown = append(n.shown, item.VideoID)
	if len(icon) > 0 {
		n.covers++
	}
}

func (n *shownNotices) dismissNotification() { n.dismissed++ }

func TestTrackNotificationsSkipTracksStartedWhileMeiroIsInFront(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS shows no track notifications")
	}
	a, _ := playbackApp(t)
	a.settings.NotifyTrack = true
	n := &shownNotices{}
	a.notices = n
	q := tracks("a", "b", "c")

	a.play(q[0], q)
	if !slices.Equal(n.shown, []string{"a"}) || n.dismissed != 0 {
		t.Fatalf("in the background: shown %v, dismissed %d", n.shown, n.dismissed)
	}
	n.front = true
	a.trackEnded()
	if a.current.Peek().VideoID != "b" || !slices.Equal(n.shown, []string{"a"}) {
		t.Fatalf("with Meiro in front, playing %q showed %v", a.current.Peek().VideoID, n.shown)
	}
	if n.dismissed != 1 {
		t.Fatalf("the earlier track's notification was dismissed %d times, want 1", n.dismissed)
	}
	n.front = false
	a.trackEnded()
	if a.current.Peek().VideoID != "c" || !slices.Equal(n.shown, []string{"a", "c"}) || n.dismissed != 1 {
		t.Fatalf("back in the background: playing %q showed %v, dismissed %d", a.current.Peek().VideoID, n.shown, n.dismissed)
	}
}

func TestTrackNotificationLooksAtTheFrontWindowOnceItsCoverArrives(t *testing.T) {
	a, _ := playbackApp(t)
	if !a.notificationArtworkNeeded() {
		t.Skip("macOS presents playback in the notch or menu bar")
	}
	a.settings.NotifyTrack = true
	n := &shownNotices{}
	a.notices = n
	var asked []string
	a.thumbs = artwork.New(&http.Client{Transport: artworkTransport(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		if r.URL.String() == "https://img.test/b=w96-h96" {
			if n.front {
				t.Error("Meiro was in front before the second cover was asked for")
			}
			n.front = true
		}
		return redArt{}.RoundTrip(r)
	})}, func() {})
	t.Cleanup(a.thumbs.Close)
	q := tracks("a", "b")
	for i := range q {
		q[i].Thumbnail = "https://img.test/" + q[i].VideoID + "=w544-h544"
	}

	a.play(q[0], q)
	if !slices.Equal(n.shown, []string{"a"}) || n.covers != 1 {
		t.Fatalf("in the background: shown %v with %d covers", n.shown, n.covers)
	}
	a.trackEnded()
	if !slices.Contains(asked, "https://img.test/b=w96-h96") {
		t.Fatalf("the second track's cover was never asked for: %v", asked)
	}
	if a.current.Peek().VideoID != "b" || !slices.Equal(n.shown, []string{"a"}) || n.dismissed != 1 {
		t.Fatalf("focused during the download: playing %q showed %v, dismissed %d", a.current.Peek().VideoID, n.shown, n.dismissed)
	}
}

func TestRepeatModes(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b")
	a.play(q[0], q)

	a.cycleRepeat()
	a.trackEnded()
	a.trackEnded()
	if a.current.Peek().VideoID != "a" {
		t.Errorf("repeating the queue ended on %q, want a", a.current.Peek().VideoID)
	}
	a.cycleRepeat()
	before := a.stream.gen
	a.trackEnded()
	if a.current.Peek().VideoID != "a" || a.stream.gen == before {
		t.Errorf("repeating the track: current=%q, restarted=%v", a.current.Peek().VideoID, a.stream.gen != before)
	}
	a.cycleRepeat()
	if a.repeat.Peek() != repeatOff {
		t.Errorf("a third press left repeat %d", a.repeat.Peek())
	}
}

func TestARepeatedTrackIsRecordedAgain(t *testing.T) {
	a, _ := tonesApp(t, 5)
	a.historyPath = filepath.Join(t.TempDir(), "history.json")
	t.Cleanup(a.historyWriter.Wait)
	a.repeat.Set(repeatTrack)
	q := []youtube.MusicItem{song("a")}
	a.play(q[0], q)
	pollUntil(t, a, "the first play", func() bool { return len(a.history.Peek()) == 1 })
	a.trackEnded()
	pollUntil(t, a, "the repeat", func() bool { return len(a.history.Peek()) == 2 })
	if a.history.Peek()[0].VideoID != "a" || a.history.Peek()[1].VideoID != "a" {
		t.Fatalf("history = %+v, want two plays of the same track", a.history.Peek())
	}
	a.historyWriter.Wait()
	if saved := history.Read(a.historyPath); len(saved) != 2 {
		t.Errorf("saved history has %d plays, want 2", len(saved))
	}
}

func TestTurningShuffleOffPutsTheQueueBack(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c", "d")
	a.play(q[2], q)
	a.setShuffle(true)
	if a.queue.index() != 0 || a.current.Peek().VideoID != "c" {
		t.Fatalf("shuffle left %q at %d, want c at the top", a.current.Peek().VideoID, a.queue.index())
	}
	a.setShuffle(false)
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "b", "c", "d"}) {
		t.Errorf("unshuffle left %v, want the playlist's order", got)
	}
	if a.queue.index() != 2 || a.current.Peek().VideoID != "c" {
		t.Errorf("unshuffle left %q at %d, want c where it was", a.current.Peek().VideoID, a.queue.index())
	}
}

func TestQueueingATrack(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	extra := tracks("x", "y")

	a.enqueue(extra[0], false)
	a.enqueue(extra[1], true)
	if got := ids(a.queue.items()); len(got) != 5 || got[1] != "y" || got[4] != "x" {
		t.Fatalf("queue = %v, want y next and x last", got)
	}
	a.trackEnded()
	if a.current.Peek().VideoID != "y" {
		t.Errorf("the track queued to play next played %q", a.current.Peek().VideoID)
	}
}

func TestEnqueueOnAnIdleAppStartsPlaying(t *testing.T) {
	a, r := playbackApp(t)
	a.enqueue(tracks("solo")[0], false)
	if a.current.Peek().VideoID != "solo" || !r.asked("solo") {
		t.Errorf("current=%q, asked=%v", a.current.Peek().VideoID, r.asked("solo"))
	}
}

func TestAnUnplayableTrackSaysWhyAndRetries(t *testing.T) {
	a, r := playbackApp(t)
	r.err["bad"] = errors.New("yt-dlp could not resolve the audio: Video unavailable")
	a.play(tracks("bad")[0], nil)
	if a.playErr.Peek() != "This track is no longer available." || a.loading() {
		t.Fatalf("playErr=%q loading=%v", a.playErr.Peek(), a.loading())
	}
	if len(a.history.Peek()) != 0 {
		t.Errorf("the failed track was recorded: %+v", a.history.Peek())
	}
	delete(r.err, "bad")
	a.togglePlay()
	if r.count("bad") != 2 || a.playErr.Peek() != "" {
		t.Errorf("play did not resolve the track again: %d resolves, playErr %q", r.count("bad"), a.playErr.Peek())
	}
}

func TestAnUnplayableTrackShowsAReadableReason(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"yt-dlp could not resolve the audio: Video unavailable. This video is not available in your country", "This track is not available in your region."},
		{"yt-dlp could not resolve the audio: Sign in to confirm your age. This video may be inappropriate for some users.", "This track is age-restricted. Sign in to play it."},
		{"yt-dlp could not resolve the audio: Sign in to confirm you\u2019re not a bot", "YouTube wants you to sign in before it plays this track."},
		{"yt-dlp could not resolve the audio: Private video. Sign in if you've been granted access", "This track is private."},
		{"yt-dlp could not resolve the audio: This video has been removed by the uploader", "This track is no longer available."},
		{"yt-dlp could not resolve the audio: Unable to download webpage: Temporary failure in name resolution", "Could not reach YouTube. Check your connection."},
		{"yt-dlp could not resolve the audio: [youtube] M2cckDmNLMI: Requested format is not available. Use --list-formats for a list of available formats", "YouTube did not offer audio for this track. Try again later, or update Meiro."},
		{"context deadline exceeded", "Could not reach YouTube. Check your connection."},
		{"yt-dlp could not resolve the audio: something new", "This track could not be played: yt-dlp could not resolve the audio: something new"},
	} {
		a, r := playbackApp(t)
		r.err["bad"] = errors.New(tc.raw)
		tt := newTester(t, a.view, 1000, 700)
		a.play(tracks("bad")[0], nil)
		tt.Frame()
		if a.playErr.Peek() != tc.want {
			t.Errorf("%q: playErr = %q, want %q", tc.raw, a.playErr.Peek(), tc.want)
		}
		if !tt.HasText(tc.want) {
			t.Errorf("%q: the player bar does not show %q: %q", tc.raw, tc.want, tt.Texts())
		}
		if a.rawPlayErr != tc.raw {
			t.Errorf("the raw error was not kept for the log: %q", a.rawPlayErr)
		}
	}
}

func TestAnUnplayableTrackIsSkipped(t *testing.T) {
	a, r := playbackApp(t)
	r.err["b"] = errors.New("Video unavailable")
	q := tracks("a", "b", "c")
	a.play(q[1], q)
	if a.current.Peek().VideoID != "c" || a.playErr.Peek() != "" {
		t.Fatalf("current %q, playErr %q: want the track after the unplayable one playing", a.current.Peek().VideoID, a.playErr.Peek())
	}
	if !strings.Contains(a.notice, "Skipped Track b") {
		t.Errorf("notice = %q, want it to say what was skipped", a.notice)
	}
	for _, entry := range a.history.Peek() {
		if entry.VideoID == "b" {
			t.Errorf("the skipped track was recorded: %+v", a.history.Peek())
		}
	}
}

func TestSkippingStopsAfterAFewFailuresInARow(t *testing.T) {
	a, r := playbackApp(t)
	q := tracks("a", "b", "c", "d", "e", "f", "g")
	for _, id := range ids(q)[:6] {
		r.err[id] = errors.New("Temporary failure in name resolution")
	}
	a.play(q[0], q)
	if want := q[maxSkips].VideoID; a.current.Peek().VideoID != want {
		t.Fatalf("current = %q, want %q: the first %d failures are skipped and the next stays", a.current.Peek().VideoID, want, maxSkips)
	}
	if a.playErr.Peek() != "Could not reach YouTube. Check your connection." {
		t.Errorf("playErr = %q, want the error shown once the limit is reached", a.playErr.Peek())
	}
	if r.asked("e") {
		t.Error("the queue went on past the limit")
	}
	if len(a.history.Peek()) != 0 {
		t.Errorf("the unplayable tracks were recorded: %+v", a.history.Peek())
	}
	a.playVideoID("e")
	if a.current.Peek().VideoID != "g" {
		t.Errorf("current = %q, want a fresh run of skips to reach g", a.current.Peek().VideoID)
	}
}

func TestAPlayedTrackEndsTheRunOfSkips(t *testing.T) {
	a, r := playbackApp(t)
	q := tracks("a", "b", "c", "d", "e", "f")
	for _, id := range []string{"a", "b", "d", "e"} {
		r.err[id] = errors.New("Video unavailable")
	}
	a.play(q[0], q)
	a.advance()
	if a.current.Peek().VideoID != "f" || a.playErr.Peek() != "" {
		t.Errorf("current %q, playErr %q: want f playing after c", a.current.Peek().VideoID, a.playErr.Peek())
	}
}

func TestLoudnessGainAdjustsPlaybackVolumeWithoutChangingTheUserVolume(t *testing.T) {
	tests := []struct {
		name      string
		volume    float64
		loudness  float64
		normalize bool
		log       bool
		want      float64
	}{
		{"disabled", 50, -11.7, false, false, 0.5},
		{"quieter track", 50, -6, true, false, 0.9976311575},
		{"loud track", 50, 6, true, false, 0.2505936168},
		{"gain is capped", 90, -11.7, true, false, 1},
		{"logarithmic middle", 50, 0, false, true, 0.0306534300317},
		{"logarithmic ends", 0, 0, false, true, 0},
		{"logarithmic full", 100, 0, false, true, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := playbackVolume(tt.volume, tt.loudness, tt.normalize, tt.log); math.Abs(got-tt.want) > 1e-9 {
				t.Fatalf("playbackVolume(%v, %v, %t) = %v, want %v", tt.volume, tt.loudness, tt.normalize, got, tt.want)
			}
		})
	}
}

func TestLoudnessStateDoesNotCarryBetweenTracks(t *testing.T) {
	a, _ := playbackApp(t)
	a.loudness = 6
	a.loudnessOK.Set(true)
	a.enterTrack(tracks("next")[0], true)
	if a.loudness != 0 || a.loudnessOK.Peek() {
		t.Fatalf("new track inherited loudness %v (known=%t)", a.loudness, a.loudnessOK.Peek())
	}
}

func TestLoudnessFailureDoesNotBlockPlayback(t *testing.T) {
	a, r := playbackApp(t)
	a.settings.NormalizeLoudness = true
	auth, err := youtube.NewCookieAuth("SAPISID=test", youtube.CookieOptions{})
	if err != nil {
		t.Fatal(err)
	}
	a.account.session.Set(&session{client: youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: playbackRoundTrip(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("metadata unavailable")
	})}})})
	a.play(tracks("song")[0], tracks("song"))
	if !r.asked("song") || a.playErr.Peek() != "" {
		t.Fatalf("loudness lookup blocked playback: asked=%v error=%q", r.asked("song"), a.playErr.Peek())
	}
}

func TestLoudnessSurvivesTheStreamResolving(t *testing.T) {
	a, _ := playbackApp(t)
	a.settings.NormalizeLoudness = true
	auth, err := youtube.NewCookieAuth("SAPISID=test", youtube.CookieOptions{})
	if err != nil {
		t.Fatal(err)
	}
	a.account.session.Set(&session{client: youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: playbackRoundTrip(func(*http.Request) (*http.Response, error) {
		body := `{"playerConfig":{"audioConfig":{"loudnessDb":6}}}`
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}})})
	want := playbackVolume(a.volume, 6, true, false)
	a.play(tracks("song")[0], tracks("song"))
	if !a.loudnessOK.Peek() || math.Abs(a.player.Volume()-want) > 1e-9 {
		t.Fatalf("first play: loudness known=%t, volume %v, want %v", a.loudnessOK.Peek(), a.player.Volume(), want)
	}
	a.play(tracks("song")[0], tracks("song"))
	if !a.loudnessOK.Peek() || math.Abs(a.player.Volume()-want) > 1e-9 {
		t.Fatalf("replay: loudness known=%t, volume %v, want %v", a.loudnessOK.Peek(), a.player.Volume(), want)
	}
}

func TestLoudnessIsFetchedWhileTheStreamResolves(t *testing.T) {
	a, _ := playbackApp(t)
	a.settings.NormalizeLoudness = true
	a.volume = 50
	a.player.SetVolume(a.volume / 100)
	auth, err := youtube.NewCookieAuth("SAPISID=test", youtube.CookieOptions{})
	if err != nil {
		t.Fatal(err)
	}
	resolving := make(chan struct{})
	a.account.session.Set(&session{client: youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: playbackRoundTrip(func(req *http.Request) (*http.Response, error) {
		select {
		case <-resolving:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
		body := `{"playerConfig":{"audioConfig":{"loudnessDb":6}}}`
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}})})
	urls := a.streams
	a.streams = audio.NewURLs(func(ctx context.Context, videoID string) (string, time.Duration, error) {
		close(resolving)
		return urls.Get(ctx, videoID)
	})
	a.play(tracks("song")[0], tracks("song"))
	want := playbackVolume(50, 6, true, false)
	if !a.loudnessOK.Peek() || math.Abs(a.player.Volume()-want) > 1e-9 {
		t.Fatalf("after playing: loudness known=%t, volume %v, want %v", a.loudnessOK.Peek(), a.player.Volume(), want)
	}
}

func TestNormalizationToggleImmediatelyUpdatesPlayerVolume(t *testing.T) {
	a, _ := playbackApp(t)
	a.volume = 50
	a.current.Set(tracks("song")[0])
	a.loudnessMap.Put("song", youtube.Loudness{LoudnessDB: 6})
	a.applyLoudness()
	a.setNormalizeLoudness(true)
	if got, want := a.player.Volume(), playbackVolume(50, 6, true, false); math.Abs(got-want) > 1e-9 {
		t.Fatalf("enabling normalization set volume to %v, want %v", got, want)
	}
	a.setNormalizeLoudness(false)
	if got, want := a.player.Volume(), 0.5; got != want {
		t.Fatalf("disabling normalization set volume to %v, want %v", got, want)
	}
}

func TestVolumeAndMutePersistToSettings(t *testing.T) {
	a, _ := playbackApp(t)
	a.volume = 30
	a.toggleMute()
	a.toggleMute()
	if a.settings.Volume != 30 {
		t.Errorf("unmuting the startup volume restored %v, want 30", a.settings.Volume)
	}
	a.setVolume(30)
	if a.settings.Volume != 30 || a.player.Volume() != 0.3 {
		t.Errorf("volume: settings %v, player %v", a.settings.Volume, a.player.Volume())
	}
	a.toggleMute()
	if a.player.Volume() != 0 {
		t.Errorf("mute left the player at %v", a.player.Volume())
	}
	a.toggleMute()
	if a.settings.Volume != 30 {
		t.Errorf("unmuting restored %v, want 30", a.settings.Volume)
	}
	a.setVolume(15)
	a.setVolume(0)
	a.toggleMute()
	if a.settings.Volume != 15 {
		t.Errorf("unmuting after the slider went to 0 restored %v, want 15", a.settings.Volume)
	}
	a.setVolume(500)
	if a.settings.Volume != 100 {
		t.Errorf("volume is not clamped: %v", a.settings.Volume)
	}
}

type playbackRoundTrip func(*http.Request) (*http.Response, error)

func (roundTrip playbackRoundTrip) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
}

func TestSignedInPlaybackReportsHistoryOnlyAfterAudioStarts(t *testing.T) {
	a, r := tonesApp(t, 2)
	auth, err := youtube.NewCookieAuth("SAPISID=test", youtube.CookieOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var reports atomic.Int32
	a.account.session.Set(&session{client: youtube.NewClient(youtube.Options{
		CookieAuth: auth,
		HTTPClient: &http.Client{Transport: playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
			body := `{"playbackTracking":{"videostatsPlaybackUrl":{"baseUrl":"https://s.youtube.com/api/stats/playback?docid=song"}}}`
			if request.Method == http.MethodGet {
				reports.Add(1)
				body = ""
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})},
	})})

	r.err["unavailable"] = errors.New("Requested format is not available")
	a.play(tracks("unavailable")[0], nil)
	if reports.Load() != 0 {
		t.Fatalf("reported failed playback %d times", reports.Load())
	}

	a.play(tracks("song")[0], nil)
	pollUntil(t, a, "signed-in playback report", func() bool {
		return reports.Load() == 1 && a.player.Playing()
	})
	if len(a.history.Peek()) != 1 || a.history.Peek()[0].VideoID != "song" {
		t.Errorf("local history = %+v, want the track that started", a.history.Peek())
	}
}

func TestAutoPlayFetchesAndQueuesRecommendations(t *testing.T) {
	var requests atomic.Int32
	client := youtube.NewClient(youtube.Options{
		HTTPClient: &http.Client{Transport: playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
			requests.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"contents":{"playlistPanelRenderer":{"contents":[{"playlistPanelVideoRenderer":{"videoId":"recommended","title":{"runs":[{"text":"Recommended track"}]}}}]}}}`)),
				Request:    request,
			}, nil
		})},
	})
	a, _ := playbackApp(t)
	a.account.public = client
	a.settings.AutoPlay = true
	q := tracks("a")
	a.play(q[0], q)

	if requests.Load() != 1 {
		t.Fatalf("up-next requests = %d, want one", requests.Load())
	}
	if a.upNext.load.busy() {
		t.Fatal("up-next task remained busy after a successful response")
	}
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "recommended"}) {
		t.Fatalf("queue = %v, want chosen and recommended tracks", got)
	}
	if a.queue.recStart() != 1 || a.upNext.err.Peek() != "" {
		t.Errorf("recommendation boundary = %d, error = %q", a.queue.recStart(), a.upNext.err.Peek())
	}
}

func TestExpiredRestoredPlaylistAllowsAutoPlay(t *testing.T) {
	a, _ := playbackApp(t)
	var continuations, recommendations int
	a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
		asked, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		status := http.StatusOK
		body := `{"contents":{"playlistPanelRenderer":{"contents":[{"playlistPanelVideoRenderer":{"videoId":"recommended","title":{"runs":[{"text":"Recommended track"}]}}}]}}}`
		switch {
		case strings.Contains(string(asked), `"continuation":"expired"`):
			continuations++
			status, body = http.StatusBadRequest, `{}`
		case strings.HasSuffix(request.URL.Path, "/next"):
			recommendations++
		default:
			request.Body = io.NopCloser(strings.NewReader(string(asked)))
			return fakeMusic{}.RoundTrip(request)
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})}})
	path := filepath.Join(t.TempDir(), "playback.json")
	var writer playstate.Writer
	writer.Path = path
	writer.Save(playstate.State{Items: tracks("first", "last"), Index: 0, RecStart: -1, PlaylistMore: "expired"})
	writer.Wait()
	a.settings.AutoPlay = true
	a.restorePlayback(path)
	tt := newTester(t, a.view, 1000, 700)
	if err := tt.Click("Play"); err != nil {
		t.Fatal(err)
	}
	if a.queue.playlistMore() != "" || continuations != 1 || recommendations != 1 || a.queue.recStart() != 2 {
		t.Fatalf("expired continuation blocked recommendations: token=%q browse=%d next=%d queue=%v", a.queue.playlistMore(), continuations, recommendations, ids(a.queue.items()))
	}
	if err := tt.Click("Next"); err != nil {
		t.Fatal(err)
	}
	if continuations != 1 || a.current.Peek().VideoID != "last" {
		t.Fatalf("track change retried expired continuation: browse=%d current=%q", continuations, a.current.Peek().VideoID)
	}
	a.persistPlayback()
	a.playSave.writer.Wait()
	if state := playstate.Load(path); state.PlaylistMore != "" {
		t.Fatal("expired continuation was persisted again")
	}
}

func TestAutoPlayRetriesRecommendationsWhenChosenQueueRunsOut(t *testing.T) {
	var requests atomic.Int32
	client := youtube.NewClient(youtube.Options{
		HTTPClient: &http.Client{Transport: playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
			count := requests.Add(1)
			response := `{"contents":{"playlistPanelRenderer":{"contents":[]}}}`
			if count == 2 {
				body, err := io.ReadAll(request.Body)
				if err != nil {
					return nil, err
				}
				if !strings.Contains(string(body), `"playlistId":"RDAMVMlast"`) || strings.Contains(string(body), `"playlistIndex"`) {
					t.Errorf("exhausted playlist did not start the last track's mix: %s", body)
					return nil, errors.New("expected a fresh mix after the playlist")
				}
				response = `{"contents":{"playlistPanelRenderer":{"contents":[{"playlistPanelVideoRenderer":{"videoId":"recommended","title":{"runs":[{"text":"Recommended track"}]}}}]}}}`
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(response)),
				Request:    request,
			}, nil
		})},
	})
	a, _ := playbackApp(t)
	a.account.public = client
	a.settings.AutoPlay = true
	q := tracks("first", "last")
	index := 0
	a.playFrom(q[0], q, 0, youtube.UpNextOptions{PlaylistID: "PLchosen", PlaylistIndex: &index}, "Chosen playlist")
	if requests.Load() != 1 || a.queue.len() != 2 {
		t.Fatalf("initial fetch: requests=%d queue=%v", requests.Load(), ids(a.queue.items()))
	}

	a.trackEnded()
	if a.current.Peek().VideoID != "last" {
		t.Fatalf("current track = %q, want last chosen track", a.current.Peek().VideoID)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests after final chosen track started = %d, want retry", requests.Load())
	}
	if a.upNext.load.busy() {
		t.Fatal("recommendation retry remained busy after successful response")
	}
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"first", "last", "recommended"}) {
		t.Fatalf("queue after retry = %v, want recommendation appended", got)
	}
}

func TestAutoPlayStopsWhenEveryRecommendationIsDisliked(t *testing.T) {
	var requests atomic.Int32
	client := youtube.NewClient(youtube.Options{
		HTTPClient: &http.Client{Transport: playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
			count := requests.Add(1)
			body := `{"contents":{"playlistPanelRenderer":{"contents":[],"continuations":[{"nextContinuationData":{"continuation":"disliked-1"}}]}}}`
			switch count {
			case 2:
				body = `{"contents":{"playlistPanelContinuation":{"contents":[{"playlistPanelVideoRenderer":{"videoId":"disliked-1","title":{"runs":[{"text":"Disliked one"}]},"menu":{"menuRenderer":{"topLevelButtons":[{"likeButtonRenderer":{"likeStatus":"DISLIKE"}}]}}}}],"continuations":[{"nextContinuationData":{"continuation":"disliked-2"}}]}}}`
			case 3:
				body = `{"contents":{"playlistPanelContinuation":{"contents":[{"playlistPanelVideoRenderer":{"videoId":"disliked-2","title":{"runs":[{"text":"Disliked two"}]},"menu":{"menuRenderer":{"topLevelButtons":[{"likeButtonRenderer":{"likeStatus":"DISLIKE"}}]}}}}]}}}`
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    request,
			}, nil
		})},
	})
	a, _ := playbackApp(t)
	a.account.public = client
	a.settings.AutoPlay, a.settings.AutoSkipDisliked = true, true
	q := tracks("chosen")
	a.play(q[0], q)
	if requests.Load() != 1 || a.upNext.token != "disliked-1" {
		t.Fatalf("initial recommendations: requests=%d token=%q", requests.Load(), a.upNext.token)
	}

	a.trackEnded()
	if requests.Load() != 3 {
		t.Fatalf("recommendation pages requested = %d, want the initial page and both continuations", requests.Load())
	}
	if a.upNext.waiting || a.upNext.load.busy() {
		t.Fatalf("playback kept waiting after the disliked recommendations arrived: waiting=%t busy=%t", a.upNext.waiting, a.upNext.load.busy())
	}
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"chosen", "disliked-1", "disliked-2"}) {
		t.Fatalf("queue = %v, want both disliked recommendations", got)
	}
	if a.player.Playing() || a.notice != "Playback stopped because every remaining track is disliked" {
		t.Fatalf("playback stop: playing=%t notice=%q", a.player.Playing(), a.notice)
	}
}

func TestAutoPlayCompletesWhenNoRecommendationsAreReturned(t *testing.T) {
	var requests atomic.Int32
	client := youtube.NewClient(youtube.Options{
		HTTPClient: &http.Client{Transport: playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
			requests.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"contents":{"playlistPanelRenderer":{"contents":[]}}}`)),
				Request:    request,
			}, nil
		})},
	})
	a, _ := playbackApp(t)
	a.account.public = client
	a.settings.AutoPlay = true
	q := tracks("a")
	a.play(q[0], q)

	if requests.Load() != 1 {
		t.Fatalf("up-next requests = %d, want one", requests.Load())
	}
	if a.upNext.load.busy() {
		t.Fatal("up-next task remained busy after an empty successful response")
	}
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("queue = %v, want only the chosen track", got)
	}
}

func TestPlayingATrackThroughToTheEnd(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	tone := filepath.Join(t.TempDir(), "tone.wav")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", tone).CombinedOutput(); err != nil {
		t.Fatalf("making a tone: %v: %s", err, out)
	}
	a, r := playbackApp(t)
	r.file = tone
	q := tracks("a", "b")
	a.play(q[0], q)

	deadline := time.Now().Add(15 * time.Second)
	heard := map[string]bool{}
	for time.Now().Before(deadline) {
		a.update(a.poll)
		if a.player.Position() > 0 {
			heard[a.current.Peek().VideoID] = true
		}
		if a.queue.index() == 1 && heard["b"] && !a.player.Active() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.queue.index() != 1 || !heard["a"] || !heard["b"] || a.player.Active() {
		t.Fatalf("heard %v, index %d, active %v: want both tracks played and the queue stopped", heard, a.queue.index(), a.player.Active())
	}
	if a.playErr.Peek() != "" {
		t.Errorf("playErr = %q", a.playErr.Peek())
	}
	if len(a.history.Peek()) != 2 || a.history.Peek()[0].VideoID != "a" || a.history.Peek()[1].VideoID != "b" {
		t.Errorf("history = %+v, want only the two tracks that started", a.history.Peek())
	}

	a.togglePlay()
	waitPlaying := time.Now().Add(5 * time.Second)
	for !a.player.Playing() && time.Now().Before(waitPlaying) {
		a.update(a.poll)
		time.Sleep(10 * time.Millisecond)
	}
	if !a.player.Playing() {
		t.Error("play did not restart the ended track")
	}
	a.togglePlay()
	if !a.player.Paused() {
		t.Error("play did not pause a playing track")
	}
}

func deferredRunner(a *app) (drain func()) {
	var pending []func()
	a.run = func(work func()) { pending = append(pending, work) }
	return func() {
		queued := len(pending)
		for i := range queued {
			pending[i]()
		}
		pending = pending[queued:]
	}
}

func TestSeekingMovesThePlayerOffTheMainThread(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	tone := filepath.Join(t.TempDir(), "tone.wav")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=duration=15", tone).CombinedOutput(); err != nil {
		t.Fatalf("making a tone: %v: %s", err, out)
	}
	a, r := playbackApp(t)
	r.file = tone
	drain := deferredRunner(a)
	q := tracks("a", "b")
	a.play(q[0], q)
	drain()
	if !a.player.Active() {
		t.Fatal("the track never reached the player")
	}

	a.seek(3 * time.Second)
	if got := a.player.Position(); got > 2*time.Second {
		t.Fatalf("the player moved to %v on the main thread, want the seek queued", got)
	}
	a.seek(9 * time.Second)
	drain()
	if got := a.player.Position(); got < 2*time.Second || got >= 8*time.Second {
		t.Fatalf("position after the first seek = %v, want about 3s", got)
	}
	drain()
	if got := a.player.Position(); got < 8*time.Second {
		t.Fatalf("position after the second seek = %v, want about 9s", got)
	}

	a.player.Pause()
	a.total.Set(15 * time.Second)
	a.scrub = 9
	tt := newTester(t, a.view, 1280, 800)
	tt.Frame()
	tabTo(t, tt, "Position")
	tt.Key(0, ui.KeyHome)
	drain()
	if got := a.player.Position(); got > time.Second {
		t.Fatalf("Home left playback at %v, want the start", got)
	}
	tt.Key(0, ui.KeyRight)
	drain()
	if got := a.player.Position(); got < 100*time.Millisecond || got > time.Second {
		t.Fatalf("Right sought to %v, want 150ms (1%% of 15s)", got)
	}
}

func TestACachedTrackPlaysWithoutResolving(t *testing.T) {
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mp4")
		_, _ = w.Write([]byte("audio"))
	}))
	defer media.Close()
	cache, _, err := audio.Open(t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	cache.Add("three", media.URL+"/three")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := cache.Get("three"); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the track was never cached")
		}
		time.Sleep(5 * time.Millisecond)
	}

	a, r := playbackApp(t)
	a.replaceAudioCache(cache)
	a.play(tracks("three")[0], nil)
	if r.asked("three") {
		t.Error("a cached track was resolved anyway")
	}
	if a.current.Peek().VideoID != "three" || a.stream.busy() {
		t.Errorf("current=%q resolving=%v", a.current.Peek().VideoID, a.stream.busy())
	}
}

func TestABrokenStreamResumesFromItsPosition(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	tone := filepath.Join(t.TempDir(), "tone.wav")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=duration=30", tone).CombinedOutput(); err != nil {
		t.Fatalf("making a tone: %v: %s", err, out)
	}
	expired := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "expired", http.StatusForbidden)
	}))
	defer expired.Close()

	a, r := playbackApp(t)
	r.url = func(_ string, n int) (string, error) {
		if n == 1 {
			return expired.URL + "/a.m4a", nil
		}
		return tone, nil
	}
	a.play(tracks("a")[0], nil)
	a.player.Seek(12 * time.Second)
	waitFor(t, func() bool { return a.player.Failure() != "" })

	waitFor(t, func() bool {
		a.update(a.poll)
		return a.player.Playing() && a.player.Failure() == ""
	})
	if got := r.count("a"); got != 2 {
		t.Errorf("resolved %d times, want 2: the expired URL must not be served from memory", got)
	}
	if pos := a.player.Position(); pos < 12*time.Second {
		t.Errorf("position %v, want playback to go on from 12s", pos)
	}
	if a.playErr.Peek() != "" || a.current.Peek().VideoID != "a" {
		t.Errorf("playErr %q, current %q", a.playErr.Peek(), a.current.Peek().VideoID)
	}
}

func TestAPodcastEpisodeComesBackWhereItStopped(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	tone := filepath.Join(t.TempDir(), "tone.wav")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=duration=120", tone).CombinedOutput(); err != nil {
		t.Fatalf("making a tone: %v: %s", err, out)
	}
	a, r := playbackApp(t)
	r.url = func(string, int) (string, error) { return tone, nil }
	saved := filepath.Join(t.TempDir(), "playback.json")
	a.playSave.writer.Path = saved
	a.router.Push("/podcast/MPSPPLshow")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	if !tt.HasText("Slow Talk") || !tt.HasText("Episode One") || tt.HasText("Shuffle") {
		t.Fatalf("the show page reads %q", tt.Texts())
	}
	playing := func(id string) func() bool {
		return func() bool { a.update(a.poll); return a.current.Peek().VideoID == id && a.player.Playing() }
	}

	if err := tt.Click("Episode One"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, playing("ep-1"))
	a.player.Seek(70 * time.Second)
	waitFor(t, func() bool { return a.player.Position() >= 70*time.Second })
	if err := tt.Click("Episode Two"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, playing("ep-2"))
	a.savePlayback(0)
	a.playSave.writer.Wait()
	if episodes := playstate.Load(saved).Episodes; len(episodes) != 1 || episodes[0].VideoID != "ep-1" || episodes[0].Position < 70*time.Second {
		t.Errorf("the saved episodes are %v, want ep-1 at 70s or past it", episodes)
	}

	if err := tt.Click("Episode One"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, playing("ep-1"))
	if pos := a.player.Position(); pos < 70*time.Second {
		t.Errorf("episode one came back at %v, want where it stopped, 70s or past it", pos)
	}
}

func TestEpisodesAndMusicPlayAtTheirOwnChosenSpeeds(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	tone := filepath.Join(t.TempDir(), "tone.wav")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=duration=120", tone).CombinedOutput(); err != nil {
		t.Fatalf("making a tone: %v: %s", err, out)
	}
	a, r := playbackApp(t)
	r.url = func(string, int) (string, error) { return tone, nil }
	a.router.Push("/podcast/MPSPPLshow")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	playing := func(id string) func() bool {
		return func() bool { a.update(a.poll); return a.current.Peek().VideoID == id && a.player.Playing() }
	}

	if err := tt.Click("Episode One"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, playing("ep-1"))
	a.player.Seek(70 * time.Second)
	waitFor(t, func() bool { return a.player.Position() >= 70*time.Second })
	tt.Frame()
	if err := tt.Click("Playback speed: 1×"); err != nil {
		t.Fatalf("no playback speed menu for an episode: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Playback speed"); err != nil {
		t.Fatalf("no row leading to the speeds: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("2×"); err != nil {
		t.Fatalf("no 2× in the playback speed menu: %v in %q", err, tt.Texts())
	}
	waitFor(t, func() bool { a.update(a.poll); return a.player.Speed() == 2 && a.player.Playing() })
	if a.current.Peek().VideoID != "ep-1" || a.player.Position() < 70*time.Second {
		t.Errorf("after the change %s plays at %v, want ep-1 from 70s or past it", a.current.Peek().VideoID, a.player.Position())
	}
	tt.Frame()
	if !tt.HasText("Playback speed: 2×") || a.settings.PodcastSpeed != 2 {
		t.Errorf("the overflow button shows %q and the setting is %v, want 2×", tt.Texts(), a.settings.PodcastSpeed)
	}

	a.play(tracks("song")[0], nil)
	waitFor(t, playing("song"))
	if got := a.player.Speed(); got != 1 {
		t.Errorf("a song plays at %v×, want its own pace until music has a speed", got)
	}
	tt.Frame()
	if err := tt.Click("Playback speed: 1×"); err != nil {
		t.Fatalf("no playback speed menu for a song: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Playback speed"); err != nil {
		t.Fatalf("no row leading to the speeds: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("1.5×"); err != nil {
		t.Fatalf("no 1.5× in the playback speed menu: %v in %q", err, tt.Texts())
	}
	waitFor(t, func() bool { a.update(a.poll); return a.player.Speed() == 1.5 && a.player.Playing() })
	if a.settings.MusicSpeed != 1.5 || a.settings.PodcastSpeed != 2 {
		t.Errorf("music speed %v and podcast speed %v, want 1.5 and the 2 kept", a.settings.MusicSpeed, a.settings.PodcastSpeed)
	}

	if err := tt.Click("Episode Two"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, playing("ep-2"))
	if got := a.player.Speed(); got != 2 {
		t.Errorf("the next episode plays at %v×, want the 2× chosen", got)
	}
}

func TestPodcastEpisodeSyncsResumeProgressWithTheAccount(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	tone := filepath.Join(t.TempDir(), "tone.wav")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=duration=120", tone).CombinedOutput(); err != nil {
		t.Fatalf("making a tone: %v: %s", err, out)
	}
	for _, test := range []struct {
		name      string
		signedIn  bool
		local     time.Duration
		wantStart time.Duration
	}{
		{name: "account progress", signedIn: true, wantStart: 45 * time.Second},
		{name: "local position wins", signedIn: true, local: 70 * time.Second, wantStart: 70 * time.Second},
		{name: "signed out ignores account hint", wantStart: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			a, r := playbackApp(t)
			r.url = func(string, int) (string, error) { return tone, nil }
			var tracking []*http.Request
			if test.signedIn {
				auth, err := youtube.NewCookieAuth("SAPISID=test", youtube.CookieOptions{})
				if err != nil {
					t.Fatal(err)
				}
				client := youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
					body := `{"playbackTracking":{"videostatsPlaybackUrl":{"baseUrl":"https://s.youtube.com/api/stats/playback?docid=ep"},"videostatsWatchtimeUrl":{"baseUrl":"https://s.youtube.com/api/stats/watchtime?docid=ep"}}}`
					if request.Method == http.MethodGet {
						tracking = append(tracking, request)
						body = ""
					}
					return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
				})}})
				a.account.session.Set(&session{client: client})
			}
			item := youtube.MusicItem{VideoID: "episode", Title: "Episode", Kind: youtube.KindEpisode, ProgressPercent: 25}
			if test.local > 0 {
				a.episodes = []playstate.Episode{{VideoID: item.VideoID, Position: test.local}}
			}
			a.play(item, []youtube.MusicItem{item})
			waitFor(t, func() bool { return a.player.Playing() })
			if got := a.player.Position(); got < test.wantStart {
				t.Errorf("episode started at %s, want at least %s", got, test.wantStart)
			}
			if test.signedIn {
				if len(tracking) != 1 || tracking[0].URL.Path != "/api/stats/playback" {
					t.Fatalf("episode start pings = %v, want one playback ping", tracking)
				}
				a.pause()
				if len(tracking) != 2 || tracking[1].URL.Path != "/api/stats/watchtime" || tracking[1].URL.Query().Get("final") != "1" {
					t.Errorf("pause pings = %v, want final watch-time ping", tracking)
				}
			}
		})
	}
}

func TestAStreamThatStaysBrokenGivesUpAfterTheRetries(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	expired := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "expired", http.StatusForbidden)
	}))
	defer expired.Close()

	a, r := playbackApp(t)
	r.url = func(videoID string, n int) (string, error) {
		if n%2 == 0 {
			return "", errors.New("Temporary failure in name resolution")
		}
		return expired.URL + "/" + videoID + ".m4a", nil
	}
	q := tracks("a")
	a.play(q[0], q)
	waitFor(t, func() bool {
		a.update(a.poll)
		return a.playErr.Peek() != "" && !a.stream.busy()
	})
	if got, want := r.count("a"), 1+maxRecoveries; got != want {
		t.Errorf("resolved %d times, want the first play and %d retries", got, maxRecoveries)
	}
	if a.playErr.Peek() == "" || a.current.Peek().VideoID != "a" {
		t.Errorf("playErr %q, current %q: want the failure shown on the track", a.playErr.Peek(), a.current.Peek().VideoID)
	}
}

func TestAStreamThatBreaksOffAtTheEndPlaysTheNextTrack(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	tone := filepath.Join(t.TempDir(), "tone.wav")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=duration=3", tone).CombinedOutput(); err != nil {
		t.Fatalf("making a tone: %v: %s", err, out)
	}
	data, err := os.ReadFile(tone)
	if err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(t.TempDir(), "broken.wav")
	if err := os.WriteFile(broken, data[:len(data)-4000], 0o644); err != nil {
		t.Fatal(err)
	}

	a, r := playbackApp(t)
	r.file = broken
	q := tracks("a", "b")
	a.play(q[0], q)

	waitFor(t, func() bool { return a.player.Failure() != "" })
	waitFor(t, func() bool { return a.total.Peek()-a.player.Position() <= endOfTrackLead })

	a.update(a.poll)
	if got := r.count("a"); got != 1 {
		t.Errorf("the track was resolved %d times, want the break to end it rather than find it again", got)
	}
	if a.current.Peek().VideoID != "b" || a.queue.index() != 1 {
		t.Errorf("after the break: playing %q at %d, want b", a.current.Peek().VideoID, a.queue.index())
	}
	if a.playErr.Peek() != "" {
		t.Errorf("playErr = %q", a.playErr.Peek())
	}
}

func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEditingTheQueueFromItsPanel(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c", "d")
	a.play(q[0], q)
	a.nowPlaying.open.Set(true)
	a.nowPlaying.queueOnly.Set(true)
	a.nowPlaying.playerShown = true
	tt := newTester(t, panelView(a), 1000, 700)

	rowB, ok := tt.Find("Track b")
	if !ok {
		t.Fatalf("no row: %q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: rowB.X + rowB.W/2, Y: rowB.Y + rowB.H/2})
	tt.Frame()
	var heights []float32
	for _, label := range []string{"Play next", "Move up", "Move down", "Remove from queue", "Start radio", "Add to playlist", "Copy"} {
		e, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q entry: %q", label, tt.Texts())
		}
		heights = append(heights, e.H)
	}
	for _, h := range heights {
		if h != heights[0] {
			t.Fatalf("the menu's entries have different heights: %v", heights)
		}
	}
	if err := tt.Click("Remove from queue"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "c", "d"}) {
		t.Fatalf("after remove: %v", got)
	}

	from, ok1 := tt.Find("Track d")
	to, ok2 := tt.Find("Track c")
	if !ok1 || !ok2 {
		t.Fatalf("rows missing: %q", tt.Texts())
	}
	fx, fy := from.X+from.W/2, from.Y+from.H/2
	tt.Press(ui.Point{X: fx, Y: fy}, 0)
	for y := fy; y > to.Y; y -= 4 {
		tt.MoveTo(ui.Point{X: fx, Y: y})
	}
	tt.MoveTo(ui.Point{X: fx, Y: to.Y + 2})
	tt.Release(ui.Point{X: fx, Y: to.Y + 2})
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "d", "c"}) {
		t.Fatalf("after drag: %v", got)
	}

	rowA, ok := tt.Find("Track a")
	if !ok {
		t.Fatalf("no row: %q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: rowA.X + rowA.W/2, Y: rowA.Y + rowA.H/2})
	tt.Frame()
	if tt.HasText("Remove from queue") {
		t.Errorf("the track playing offers a remove: %q", tt.Texts())
	}
	a.menu.close()
	a.sync()
	tt.Frame()

	if err := tt.Click("Clear queue"); err != nil {
		t.Fatal(err)
	}
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a"}) || a.current.Peek().VideoID != "a" {
		t.Errorf("after clear: %v, playing %q", got, a.current.Peek().VideoID)
	}
}

func TestPlayingAQueuedTrackNext(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c", "d")
	a.play(q[0], q)
	a.nowPlaying.open.Set(true)
	a.nowPlaying.queueOnly.Set(true)
	a.nowPlaying.playerShown = true
	tt := newTester(t, panelView(a), 1000, 700)

	rowD, ok := tt.Find("Track d")
	if !ok {
		t.Fatalf("no row: %q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: rowD.X + rowD.W/2, Y: rowD.Y + rowD.H/2})
	tt.Frame()
	if err := tt.Click("Play next"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "d", "b", "c", "d"}) {
		t.Fatalf("after Play next: %v", got)
	}
	if a.menu.open.Peek() {
		t.Error("the menu stayed open after Play next")
	}
	if a.current.Peek().VideoID != "a" || a.queue.index() != 0 {
		t.Errorf("Play next changed the track playing: %q at %d", a.current.Peek().VideoID, a.queue.index())
	}

	rowD, ok = tt.Find("Track d")
	if !ok {
		t.Fatalf("the copied row is missing: %q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: rowD.X + rowD.W/2, Y: rowD.Y + rowD.H/2})
	tt.Frame()
	if !tt.HasText("Play next") {
		t.Errorf("the song that plays next offers no Play next: %q", tt.Texts())
	}
	a.menu.close()
	a.sync()
	tt.Frame()
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "d", "b", "c", "d"}) {
		t.Errorf("opening the menu changed the queue: %v", got)
	}
}

func TestAQueueRowShowsItsActionsUnderThePointer(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c")
	for i, duration := range []string{"3:42", "2:18", "4:05"} {
		q[i].Duration = duration
	}
	a.downloads.lib.Add(offline.Song{Item: youtube.MusicItem{VideoID: "b", Title: "Track b"}})
	a.play(q[0], q)
	a.nowPlaying.open.Set(true)
	a.nowPlaying.queueOnly.Set(true)
	a.nowPlaying.playerShown = true
	tt := newTester(t, panelView(a), 1000, 700)
	tt.Frame()

	row, ok := tt.Find("Track b")
	if !ok {
		t.Fatalf("no row: %q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	tt.Frame()
	if tt.HasText("Downloaded") {
		t.Errorf("a queue row carries the download mark: %q", tt.Texts())
	}
	length, ok := tt.Find("2:18")
	if !ok {
		t.Fatalf("no length: %q", tt.Texts())
	}
	cross, ok := tt.Find("Remove Track b from queue")
	if !ok {
		t.Fatalf("no cross: %q", tt.Texts())
	}
	if cross.X+cross.W > length.X {
		t.Errorf("the cross ends at %.0f, inside the length that starts at %.0f", cross.X+cross.W, length.X)
	}
	if gap := length.X - (cross.X + cross.W); gap > 24 {
		t.Errorf("the cross sits %.0f from the length, too far to read as part of it", gap)
	}
	menu, ok := tt.Find("More options for Track b")
	if !ok {
		t.Fatalf("no menu button: %q", tt.Texts())
	}
	if !(cross.X < length.X && menu.X < length.X) {
		t.Errorf("the row reads cross at %.0f, length at %.0f, menu at %.0f", cross.X, length.X, menu.X)
	}
	if gap := row.X + row.W - (length.X + length.W); gap < 0 || gap > 12 {
		t.Errorf("the length ends %.0f DIPs from the row's edge, want it against the edge", gap)
	}
	if menu.X+menu.W < length.X+length.W {
		t.Errorf("the menu ends at %.0f before the length's edge at %.0f, want it in the length's place", menu.X+menu.W, length.X+length.W)
	}
	if err := tt.Click("More options for Track b"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.menu.open.Peek() || !tt.HasText("Remove from queue") {
		t.Errorf("the menu button did not open the row's menu: open %v, %q", a.menu.open.Peek(), tt.Texts())
	}
	a.menu.close()
	a.sync()
}

func TestAMusicListRowPlaysASongNext(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b")
	a.play(q[0], q)
	a.router.Push("/playlist/VLPL_metadata")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()

	row, ok := tt.Find("Linked Track")
	if !ok {
		t.Fatalf("no row: %q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	tt.Frame()
	if !tt.HasText("Add Linked Track to queue") || !tt.HasText("Play Linked Track next") {
		t.Fatalf("the row's hover buttons are missing: %q", tt.Texts())
	}
	if err := tt.Click("Play Linked Track next"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "linked-track", "b"}) {
		t.Fatalf("after Play next: %v", got)
	}
	if a.current.Peek().VideoID != "a" || a.queue.index() != 0 {
		t.Errorf("Play next changed the track playing: %q at %d", a.current.Peek().VideoID, a.queue.index())
	}
}

func TestAMenuButtonShowsOnHoverInEveryList(t *testing.T) {
	a := newTestApp(t)
	a.router.Push("/playlist/VLPL_metadata")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	row, ok := tt.Find("Linked Track")
	if !ok {
		t.Fatalf("no row: %q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	tt.Frame()
	if err := tt.Click("More options for Linked Track"); err != nil {
		t.Fatalf("the music list's menu button is not under the pointer: %v", err)
	}
	tt.Frame()
	if !a.menu.open.Peek() {
		t.Error("the music list's menu button did not open the menu")
	}
	a.menu.close()
	a.sync()
	tt.Frame()

	b, _ := playbackApp(t)
	q := tracks("a", "b", "c")
	b.play(q[0], q)
	b.nowPlaying.open.Set(true)
	b.nowPlaying.queueOnly.Set(true)
	b.nowPlaying.playerShown = true
	qt := newTester(t, panelView(b), 1000, 700)
	qt.Frame()
	row, ok = qt.Find("Track b")
	if !ok {
		t.Fatalf("no queue row: %q", qt.Texts())
	}
	qt.MoveTo(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	qt.Frame()
	if err := qt.Click("More options for Track b"); err != nil {
		t.Fatalf("the queue's menu button is not under the pointer: %v", err)
	}
	qt.Frame()
	if !b.menu.open.Peek() {
		t.Error("the queue's menu button did not open the menu")
	}
	b.menu.close()
	b.sync()
}

func TestADownloadedSongKeepsItsMarkOnAPage(t *testing.T) {
	a := newTestApp(t)
	a.downloads.lib.Add(offline.Song{Item: youtube.MusicItem{VideoID: "linked-track", Title: "Linked Track"}})
	a.router.Push("/playlist/VLPL_metadata")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	if !tt.HasText("Downloaded") {
		t.Errorf("the playlist row lost its download mark: %q", tt.Texts())
	}
}

func TestQueueSelectionCursorUsesRenderedRowWithRecommendations(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	a.queue.appendGenerated(tracks("recommended"))
	a.nowPlaying.open.Set(true)
	a.nowPlaying.queueOnly.Set(true)
	a.nowPlaying.playerShown = true
	tt := newTester(t, panelView(a), 1000, 700)

	if err := clickWith(tt, ui.Cmd, "Track recommended"); err != nil {
		t.Fatal(err)
	}
	row := a.queue.rowOf(3)
	if a.nowPlaying.queueSelectionCursor != row || a.current.Peek().VideoID != "a" {
		t.Fatalf("selected generated row %d with cursor %d and current %q", row, a.nowPlaying.queueSelectionCursor, a.current.Peek().VideoID)
	}

	if err := clickWith(tt, ui.Shift, "Track b"); err != nil {
		t.Fatal(err)
	}
	if a.nowPlaying.queueSelection.Len() != 3 || a.nowPlaying.queueSelectionCursor != a.queue.rowOf(1) {
		t.Fatalf("shift selection has %d items and cursor %d; want 3 items and row %d", a.nowPlaying.queueSelection.Len(), a.nowPlaying.queueSelectionCursor, a.queue.rowOf(1))
	}
}

func TestQueueSelectionMovesAndRemovesTogether(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c", "d")
	a.play(q[0], q)
	a.nowPlaying.open.Set(true)
	a.nowPlaying.queueOnly.Set(true)
	a.nowPlaying.playerShown = true
	tt := newTester(t, panelView(a), 1000, 700)
	tt.Frame()

	if err := clickWith(tt, ui.Cmd, "Track b"); err != nil {
		t.Fatal(err)
	}
	if err := clickWith(tt, ui.Cmd, "Track c"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.current.Peek().VideoID != "a" || a.nowPlaying.queueSelection.Len() != 2 {
		t.Fatalf("modifier-click selected %d tracks and started %q", a.nowPlaying.queueSelection.Len(), a.current.Peek().VideoID)
	}

	from, ok1 := tt.Find("Track b")
	to, ok2 := tt.Find("Track d")
	if !ok1 || !ok2 {
		t.Fatalf("rows missing: %q", tt.Texts())
	}
	fx, fy := from.X+from.W/2, from.Y+from.H/2
	endY := to.Y + to.H - 1
	tt.Press(ui.Point{X: fx, Y: fy}, 0)
	for y := fy; y < endY; y += 4 {
		tt.MoveTo(ui.Point{X: fx, Y: y})
	}
	tt.MoveTo(ui.Point{X: fx, Y: endY})
	tt.Release(ui.Point{X: fx, Y: endY})
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "d", "b", "c"}) {
		t.Fatalf("dragging a selected row did not move the group: %v", got)
	}
	if a.nowPlaying.queueSelection.Len() != 0 {
		t.Fatalf("queue edit kept a stale selection: %d", a.nowPlaying.queueSelection.Len())
	}

	if err := clickWith(tt, ui.Cmd, "Track b"); err != nil {
		t.Fatal(err)
	}
	if err := clickWith(tt, ui.Cmd, "Track c"); err != nil {
		t.Fatal(err)
	}
	rowD, ok := tt.Find("Track d")
	if !ok {
		t.Fatalf("no row d: %q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: rowD.X + rowD.W/2, Y: rowD.Y + rowD.H/2})
	tt.Frame()
	if a.nowPlaying.queueSelection.Len() != 2 || !tt.HasText("Remove 2 tracks") {
		t.Fatalf("context menu dropped the selection: %d, %q", a.nowPlaying.queueSelection.Len(), tt.Texts())
	}
	if err := tt.Click("Remove 2 tracks"); err != nil {
		t.Fatal(err)
	}
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "d"}) || a.current.Peek().VideoID != "a" {
		t.Fatalf("batch remove left queue %v and current %q", got, a.current.Peek().VideoID)
	}
}

func TestQueueEditsAtTheEdges(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c", "d")
	a.play(q[1], q)
	a.settings.AutoPlay = true
	a.queue.appendGenerated(tracks("r1", "r2"))
	a.enqueue(tracks("n")[0], true)

	a.removeFromQueue(a.queue.index())
	if a.current.Peek().VideoID != "b" || a.queue.len() != 7 {
		t.Fatalf("removed the current track: %v", ids(a.queue.items()))
	}
	a.removeFromQueue(0)
	if a.queue.current().VideoID != "b" || a.queue.index() != 0 {
		t.Errorf("place after removing before: %d", a.queue.index())
	}
	a.removeFromQueue(a.queue.find("d"))
	if a.queue.current().VideoID != "b" || a.queue.at(a.queue.recStart()).VideoID != "r1" {
		t.Errorf("after removing after: %v recStart %d", ids(a.queue.items()), a.queue.recStart())
	}

	a.moveQueue([]int{a.queue.rowOf(a.queue.find("c"))}, a.queue.rowOf(1))
	a.moveQueue([]int{a.queue.rowOf(a.queue.find("n"))}, a.queue.rows())
	if a.queue.playNext() != "n" || a.queue.at(a.queue.recStart()).VideoID != "r1" && a.queue.at(a.queue.recStart()).VideoID != "n" {
		t.Errorf("after drags: %v, recStart %d, playNext %q", ids(a.queue.items()), a.queue.recStart(), a.queue.playNext())
	}
	if next, ok := a.queue.next(true, repeatOff); !ok || a.queue.at(next).VideoID != "n" {
		t.Errorf("play-next lost: next %d %v", next, ok)
	}

	a.settings.AutoPlay = false
	a.clearUpcoming()
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"b"}) || a.current.Peek().VideoID != "b" {
		t.Errorf("after clear: %v", got)
	}
	a.clearUpcoming()
	a.removeFromQueue(5)
	a.moveQueue([]int{9}, 0)
	if a.queue.len() != 1 {
		t.Errorf("out-of-range edits changed the queue: %v", ids(a.queue.items()))
	}

	e := newQueue()
	e.clearUpcoming()
	if e.remove(0) || e.shift(0, 1) || e.moveRows([]int{0}, 0) || e.len() != 0 {
		t.Error("edited an empty queue")
	}
}

func tonesApp(t *testing.T, seconds int) (*app, *resolved) {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	tone := filepath.Join(t.TempDir(), "tone.wav")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=duration="+strconv.Itoa(seconds), tone).CombinedOutput(); err != nil {
		t.Fatalf("making a tone: %v: %s", err, out)
	}
	a, r := playbackApp(t)
	r.file = tone
	return a, r
}

func pollUntil(t *testing.T, a *app, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s (current %s, index %d)", what, a.current.Peek().VideoID, a.queue.index())
		}
		a.update(a.poll)
		time.Sleep(5 * time.Millisecond)
	}
	a.sync()
}

func followsWithoutPause(t *testing.T, a *app, want string) {
	t.Helper()
	pollUntil(t, a, "track "+want, func() bool {
		if a.current.Peek().VideoID != want && a.player.Ended() && !a.stream.busy() {
			t.Fatalf("the stream ended before %s took over", want)
		}
		return a.current.Peek().VideoID == want
	})
}

func TestTheNextTrackIsReadiedAndFollowsWithoutAPause(t *testing.T) {
	a, r := tonesApp(t, 1)
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	pollUntil(t, a, "the next track to be readied", func() bool { return a.player.Preloaded() == "b" })
	if a.current.Peek().VideoID != "a" {
		t.Fatalf("b was readied after a ended")
	}
	followsWithoutPause(t, a, "b")
	if a.queue.index() != 1 || a.playErr.Peek() != "" || a.stream.busy() {
		t.Errorf("after the hand over: index %d, playErr %q, stream busy %v", a.queue.index(), a.playErr.Peek(), a.stream.busy())
	}
	if n := r.count("b"); n != 1 {
		t.Errorf("b was resolved %d times, want once", n)
	}
	pollUntil(t, a, "c to be readied", func() bool { return a.player.Preloaded() == "c" })
	followsWithoutPause(t, a, "c")
}

func TestTheLastTrackIsNotFollowedByAnything(t *testing.T) {
	a, _ := tonesApp(t, 1)
	q := tracks("a")
	a.play(q[0], q)
	pollUntil(t, a, "the track to play", a.player.Playing)
	time.Sleep(50 * time.Millisecond)
	a.update(a.poll)
	if got := a.player.Preloaded(); got != "" {
		t.Fatalf("preloaded %q after the last track", got)
	}
	pollUntil(t, a, "the queue to stop", func() bool { return !a.player.Active() })
	if a.current.Peek().VideoID != "a" || a.playErr.Peek() != "" {
		t.Errorf("current %s, playErr %q", a.current.Peek().VideoID, a.playErr.Peek())
	}
}

func TestARepeatedTrackIsReadiedAgain(t *testing.T) {
	a, _ := tonesApp(t, 1)
	a.repeat.Set(repeatTrack)
	q := tracks("a", "b")
	a.play(q[0], q)
	pollUntil(t, a, "the track to be readied again", func() bool { return a.player.Preloaded() == "a" })
	pollUntil(t, a, "the hand over", func() bool {
		return a.player.Preloaded() == "" && a.player.Playing() && a.player.Position() < 500*time.Millisecond && !a.stream.busy() && a.preloaded.id == ""
	})
	if a.current.Peek().VideoID != "a" || a.queue.index() != 0 || a.player.Ended() {
		t.Errorf("repeat: current %s, index %d, ended %v", a.current.Peek().VideoID, a.queue.index(), a.player.Ended())
	}
}

func TestEditingTheQueueChangesWhatIsReadied(t *testing.T) {
	a, _ := tonesApp(t, 1)
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	pollUntil(t, a, "b to be readied", func() bool { return a.player.Preloaded() == "b" })
	a.removeFromQueue(1)
	if got := a.player.Preloaded(); got == "b" {
		t.Fatal("still holding b after its track left the queue")
	}
	followsWithoutPause(t, a, "c")
	if a.queue.index() != 1 {
		t.Errorf("index %d, want c at 1", a.queue.index())
	}
}

func TestATrackThatCannotBeResolvedIsLeftToTheSkip(t *testing.T) {
	a, r := tonesApp(t, 1)
	r.err["b"] = errors.New("Video unavailable")
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	pollUntil(t, a, "the failed attempt", func() bool { return a.preloadFailed == "b" })
	if a.player.Preloaded() != "" {
		t.Error("something is preloaded for a track that did not resolve")
	}
	n := r.count("b")
	a.update(a.poll)
	a.update(a.poll)
	if r.count("b") != n {
		t.Error("a failed preload was tried again on every poll")
	}
	pollUntil(t, a, "c to play", func() bool { return a.current.Peek().VideoID == "c" && a.player.Playing() })
	if !strings.Contains(a.notice, "Skipped Track b") {
		t.Errorf("notice = %q, want b skipped", a.notice)
	}
}

func TestSkippingWhileATrackIsReadiedPlaysTheTrackChosen(t *testing.T) {
	a, _ := tonesApp(t, 3)
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	pollUntil(t, a, "b to be readied", func() bool { return a.player.Preloaded() == "b" })
	a.playVideoID("c")
	pollUntil(t, a, "c to play", func() bool { return a.current.Peek().VideoID == "c" && a.player.Playing() })
	if a.queue.index() != 2 {
		t.Errorf("index %d, want 2", a.queue.index())
	}
	if _, ok := a.player.Advanced(); ok {
		t.Error("a hand over to b was left unseen")
	}
}

func TestSeekingNearTheEndStillHandsOver(t *testing.T) {
	a, _ := tonesApp(t, 3)
	q := tracks("a", "b")
	a.play(q[0], q)
	pollUntil(t, a, "b to be readied", func() bool { return a.player.Preloaded() == "b" })
	a.player.Pause()
	a.seek(2500 * time.Millisecond)
	a.player.Resume()
	pollUntil(t, a, "b to be readied again", func() bool { return a.player.Preloaded() == "b" || a.current.Peek().VideoID == "b" })
	followsWithoutPause(t, a, "b")
}

func TestPlayerMetadataLinksNavigateWithoutInterruptingPlayback(t *testing.T) {
	for _, dest := range []struct {
		full                 bool
		label, path, heading string
	}{
		{false, "Go to artist: Aurora Vale", "/artist/UCartist", "Artist Track"},
		{false, "Go to artist: Guest Artist", "/artist/UCguest", "Artist Track"},
		{true, "Go to artist: Aurora Vale", "/artist/UCartist", "Artist Track"},
	} {
		full := dest.full
		t.Run(strconv.FormatBool(full)+"/"+dest.label, func(t *testing.T) {
			a, r := tonesApp(t, 600)
			r.url = func(string, int) (string, error) { return r.file, nil }
			a.router.Push("/playlist/VLPL_metadata")
			tt := newTester(t, a.view, 1440, 900)
			if err := tt.Click("Linked Track"); err != nil {
				t.Fatal(err)
			}
			pollUntil(t, a, "playing", func() bool { return a.player.Playing() && a.player.Position() > 0 })
			tt.Frame()
			if full {
				if err := tt.Click("Open the player"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(time.Second)
			}
			position, resolves, seek := a.player.Position(), r.count("linked-track"), a.seekVersion
			queue, index := ids(a.queue.items()), a.queue.index()
			if full {
				tabTo(t, tt, dest.label)
				tt.Key(0, ui.KeyEnter)
				if !a.nowPlaying.closing.Peek() {
					t.Fatal("metadata navigation skipped the close animation")
				}
			} else if err := tt.Click(dest.label); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if a.router.Path() != dest.path || a.nowPlaying.open.Peek() || !tt.HasText(dest.heading) {
				t.Fatalf("metadata did not reveal its page: path %s, player %v, texts %q", a.router.Path(), a.nowPlaying.open.Peek(), tt.Texts())
			}
			if !a.player.Playing() || a.player.Position() < position || a.current.Peek().VideoID != "linked-track" || a.queue.index() != index || !slices.Equal(queue, ids(a.queue.items())) || a.seekVersion != seek || r.count("linked-track") != resolves {
				t.Fatalf("metadata navigation changed playback: playing=%v position=%v (was %v) current=%q index=%d (was %d) queue=%v (was %v) seek=%d (was %d) resolves=%d (was %d)", a.player.Playing(), a.player.Position(), position, a.current.Peek().VideoID, a.queue.index(), index, ids(a.queue.items()), queue, a.seekVersion, seek, r.count("linked-track"), resolves)
			}
			if err := tt.Click("Back"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if a.router.Path() != "/playlist/VLPL_metadata" || !tt.HasText("Unlinked Track") {
				t.Fatal("Back did not return to the source page")
			}
		})
	}
}

func TestPlayerMetadataLinksStayInMainAppAndDisappearWithTheTrack(t *testing.T) {
	a, _ := tonesApp(t, 30)
	a.router.Push("/playlist/VLPL_metadata")
	tt := newTester(t, a.view, 1000, 700)
	if err := tt.Click("Linked Track"); err != nil {
		t.Fatal(err)
	}
	pollUntil(t, a, "playing", a.player.Playing)
	if err := tt.Click("Open the player"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !hasLink(tt, "Go to album: Deep Focus") || !hasLink(tt, "Go to artist: Aurora Vale") {
		t.Fatal("main player has no metadata links")
	}
	a.notch.cutout.Set(mygo.Rectangle{Width: 180, Height: 32})
	a.settings.ShowNotch = true
	notch := newTester(t, a.notchView, 284, 38)
	if err := notch.Click("Open notch lyrics"); err != nil {
		t.Fatal(err)
	}
	notch.Resize(480, 190)
	notch.Advance(time.Second)
	mini := newTester(t, a.miniPlayer, miniWidth, miniHeight)
	for _, panel := range []*ui.Tester{mini, notch} {
		if hasLink(panel, "Go to album: Deep Focus") || hasLink(panel, "Go to artist: Aurora Vale") {
			t.Fatal("main-app metadata links leaked into a secondary player")
		}
	}
	if err := tt.Click("Next"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if a.current.Peek().VideoID != "unlinked-track" || hasLink(tt, "Go to album: Deep Focus") || hasLink(tt, "Go to artist: Aurora Vale") || !tt.HasText("Unknown artist • Unknown album") {
		t.Fatal("unlinked track inherited old destinations or lost its plain metadata")
	}
	a.player.Pause()
	a.seek(0)
	pollUntil(t, a, "the seek to the start", func() bool { return !a.seeking.busy() })
	if err := tt.Click("Previous"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !hasLink(tt, "Go to artist: Aurora Vale") {
		t.Fatal("links did not return with the track")
	}
	a.playErr.Set("This track is unavailable.")
	a.sync()
	tt.Frame()
	if !tt.HasText(a.playErr.Peek()) || hasLink(tt, "Go to artist: Aurora Vale") {
		t.Fatal("metadata links hid the playback error")
	}
}

func TestFormatUnavailableOffersHelpForTheBuild(t *testing.T) {
	for _, tc := range []struct {
		full bool
		want string
	}{
		{true, "You use the full build"},
	} {
		a, r := playbackApp(t)
		a.bundled = func(string) bool { return tc.full }
		r.err["b"] = errors.New("yt-dlp could not resolve the audio: Requested format is not available")
		tt := newTester(t, a.view, 1000, 700)
		q := tracks("a", "b", "c")
		a.play(q[1], q)
		a.sync()
		tt.Frame()
		if err := tt.Click("Learn more"); err != nil {
			t.Fatalf("full=%v: %v", tc.full, err)
		}
		tt.Frame()
		if !tt.HasText(tc.want) {
			t.Errorf("full=%v: dialog lacks %q: %q", tc.full, tc.want, tt.Texts())
		}
	}
}

func TestNarrowPlayerBarRevealsVerticalVolumeSliderOnHover(t *testing.T) {
	a, _ := playbackApp(t)
	a.current.Set(tracks("a")[0])
	tt := newTester(t, a.view, 920, 700)
	tt.Frame()
	if _, ok := tt.Find("Mute"); !ok {
		t.Fatalf("the narrow player bar hides its mute button: %q", tt.Texts())
	}
	if _, ok := tt.Find("Volume"); ok {
		t.Fatalf("the volume slider takes space before the button is hovered: %q", tt.Texts())
	}

	mute, _ := tt.Find("Mute")
	tt.MoveTo(ui.Point{X: mute.X + mute.W/2, Y: mute.Y + mute.H/2})
	volume, ok := tt.Find("Volume")
	if !ok {
		t.Fatalf("hovering Mute does not reveal the volume slider: %q", tt.Texts())
	}
	if volume.H <= volume.W {
		t.Fatalf("the narrow volume slider is not vertical: %+v", volume)
	}

	tt.MoveTo(ui.Point{X: volume.X + volume.W/2, Y: volume.Y + volume.H/2})
	if _, ok := tt.Find("Volume"); !ok {
		t.Fatal("moving onto the slider closes its hover panel")
	}
	tt.ClickAt(ui.Point{X: volume.X + volume.W/2, Y: volume.Y + 8})
	if a.volume < 95 {
		t.Fatalf("dragging the vertical slider up did not raise volume: %v", a.volume)
	}

	tt.MoveTo(ui.Point{X: 24, Y: 24})
	tt.Advance(200 * time.Millisecond) // the panel waits a moment for the pointer to come back
	if _, ok := tt.Find("Volume"); ok {
		t.Fatal("moving away from the volume control leaves its slider open")
	}
}

func TestTheWindowTitleNamesTheTrackPlaying(t *testing.T) {
	a, _ := tonesApp(t, 3)
	item := youtube.MusicItem{VideoID: "a", Title: "All Because of You", Artist: "Bill", Artists: "Bill Withers, Grover Washington"}
	if got := a.windowTitle(); got != "Meiro" {
		t.Errorf("before playing the title is %q", got)
	}
	a.play(item, []youtube.MusicItem{item})
	pollUntil(t, a, "a to play", func() bool { return a.player.Playing() })
	if got, want := a.windowTitle(), "Bill Withers, Grover Washington - All Because of You"; got != want {
		t.Errorf("while playing the title is %q, want %q", got, want)
	}
	radio := youtube.MusicItem{VideoID: "b", Title: "Kitto Coaster", Subtitle: "Ado", Kind: youtube.KindTrack}
	a.play(radio, []youtube.MusicItem{radio})
	pollUntil(t, a, "b to play", func() bool { return a.current.Peek().VideoID == "b" && a.player.Playing() })
	if got, want := a.windowTitle(), "Ado - Kitto Coaster"; got != want {
		t.Errorf("a row that links no artist leaves the title %q, want %q", got, want)
	}
	a.togglePlay()
	if got := a.windowTitle(); got != "Meiro" {
		t.Errorf("once paused the title is %q", got)
	}
}

type recordingMedia struct {
	states []systemmedia.State
}

func (r *recordingMedia) Update(state systemmedia.State) error {
	r.states = append(r.states, state)
	return nil
}

func (r *recordingMedia) Close() error { return nil }

func TestSystemMediaAndHistoryNameTheArtist(t *testing.T) {
	a, _ := tonesApp(t, 600)
	a.historyPath = filepath.Join(t.TempDir(), "history.json")
	t.Cleanup(a.historyWriter.Wait)
	media := &recordingMedia{}
	a.media = media
	a.router.Push("/playlist/VLPL_metadata")
	tt := newTester(t, a.view, 1000, 700)
	if err := tt.Click("Linked Track"); err != nil {
		t.Fatal(err)
	}
	pollUntil(t, a, "the track to play", a.player.Playing)
	if len(media.states) == 0 {
		t.Fatal("nothing was published to the media controls")
	}
	last := media.states[len(media.states)-1]
	if want := "Aurora Vale, Guest Artist"; last.Artist != want {
		t.Errorf("the media controls name the artist %q, want %q", last.Artist, want)
	}
	if want := "Deep Focus"; last.Album != want {
		t.Errorf("the media controls name the album %q, want %q", last.Album, want)
	}
	a.historyWriter.Wait()
	saved := history.Read(a.historyPath)
	if len(saved) != 1 {
		t.Fatalf("saved history = %+v", saved)
	}
	if want := "Aurora Vale, Guest Artist"; saved[0].Artist != want {
		t.Errorf("the saved history names the artist %q, want %q", saved[0].Artist, want)
	}
}

func TestClickingThePlayingQueueRowTogglesPlayback(t *testing.T) {
	a, _ := tonesApp(t, 600)
	items := tracks("a", "b")
	a.play(items[0], items)
	pollUntil(t, a, "a to play", func() bool { return a.player.Playing() })
	tt := newTester(t, a.view, 1180, 850)
	tt.Frame()
	if err := tt.Click("Track a"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	next, ok := tt.Find("Track b")
	if !ok {
		t.Fatalf("the queue shows no Track b: %q", tt.Texts())
	}
	rowA := func() { tt.ClickAt(ui.Point{X: next.X + next.W/2, Y: next.Y + next.H/2 - rowHeight}) }
	rowA()
	if !a.player.Paused() {
		t.Fatal("clicking the playing row did not pause")
	}
	rowA()
	if !a.player.Playing() || a.current.Peek().VideoID != "a" {
		t.Fatalf("clicking again did not resume: playing %v, current %q", a.player.Playing(), a.current.Peek().VideoID)
	}
	if err := tt.Click("Track b"); err != nil {
		t.Fatal(err)
	}
	pollUntil(t, a, "b to play", func() bool { return a.current.Peek().VideoID == "b" && a.player.Playing() })
}

type twoCovers struct{}

func (twoCovers) RoundTrip(request *http.Request) (*http.Response, error) {
	fill := color.RGBA{R: 220, A: 255}
	if strings.HasSuffix(request.URL.Path, "blue") {
		fill = color.RGBA{B: 220, A: 255}
	}
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = fill.R, fill.G, fill.B, fill.A
	}
	var body bytes.Buffer
	if err := png.Encode(&body, img); err != nil {
		return nil, err
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"image/png"}},
		Body:       io.NopCloser(&body),
		Request:    request,
	}, nil
}

func TestThePlayerCoverCrossfadesBetweenTracks(t *testing.T) {
	a := newTestApp(t)
	a.thumbs.Close()
	var art artFlag
	a.thumbs = artwork.New(&http.Client{Transport: twoCovers{}}, art.loaded)
	t.Cleanup(a.thumbs.Close)
	red, blue := "https://img.test/red", "https://img.test/blue"
	a.queue.restore(playstate.State{Items: []youtube.MusicItem{
		{VideoID: "fade-a", Title: "Fade A", Thumbnail: red, Kind: youtube.KindTrack},
		{VideoID: "fade-b", Title: "Fade B", Thumbnail: blue, Kind: youtube.KindTrack},
	}, Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	a.router.Push("/home")
	tt := newTester(t, a.view, 1000, 700)
	for range 20 {
		art.pump(a)
		tt.Frame()
	}
	info, ok := tt.AccessNamed("Open the player")
	if !ok {
		t.Fatalf("no player bar: %q", tt.Texts())
	}
	pixel := func() color.RGBA {
		return tt.Image().RGBAAt(int(info.Bounds.X+30), int(info.Bounds.Y+info.Bounds.H/2))
	}
	if c := pixel(); c.R < 200 || c.B > 20 {
		t.Fatalf("the first cover is %v, want red", c)
	}
	for range 20 {
		a.thumbs.Bitmap(blue, 160)
		art.pump(a)
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if a.thumbs.Bitmap(blue, 160) == nil {
		t.Fatal("the next cover did not load")
	}
	if err := tt.Click("Next"); err != nil {
		t.Fatal(err)
	}
	faded := false
	for range 20 {
		tt.Advance(25 * time.Millisecond)
		tt.Frame()
		if c := pixel(); c.R > 20 && c.B > 20 {
			faded = true
		}
	}
	if !faded {
		t.Fatal("the cover cut to the next track instead of fading")
	}
	tt.Advance(time.Second)
	for range 5 {
		tt.Frame()
	}
	if c := pixel(); c.R > 20 || c.B < 200 {
		t.Fatalf("the next cover is %v, want blue", c)
	}
}

func TestRemovingAQueuedTrackGlidesTheRowsBelowIntoPlace(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c", "d")
	a.play(q[0], q)
	a.nowPlaying.open.Set(true)
	a.nowPlaying.queueOnly.Set(true)
	a.nowPlaying.playerShown = true
	tt := newTester(t, panelView(a), 1000, 700)
	top := func() float32 {
		r, ok := tt.Find("Track d")
		if !ok {
			t.Fatalf("no row: %q", tt.Texts())
		}
		return r.Y
	}
	start := top()

	a.removeFromQueue(1)
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	tt.Frame()
	mid := top()
	tt.Advance(time.Second)
	tt.Frame()
	end := top()
	if !(end < mid && mid < start) {
		t.Fatalf("Track d was at %v, %v a moment after the removal and %v once settled; it should move in steps", start, mid, end)
	}
}

func TestNowPlayingStacksThePanelBelowInATallWindow(t *testing.T) {
	a := newTestApp(t)
	a.queue.restore(playstate.State{Items: tracks("a", "b"), Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	tt := newTester(t, a.view, 1080, 1880)
	tt.Frame()
	a.openPlayer(tabQueue, false)
	for range 5 {
		tt.Frame()
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	volume, ok := tt.Find("Volume")
	if !ok {
		t.Fatalf("no volume control: %q", tt.Texts())
	}
	upNext, okUp := tt.Find("Up next")
	related, okRelated := tt.Find("Related")
	if !okUp || !okRelated {
		t.Fatalf("a tall window hides the side panel: %q", tt.Texts())
	}
	if upNext.Y < volume.Y+volume.H {
		t.Fatalf("the panel's tabs at %.0f are not below the playback controls ending at %.0f", upNext.Y, volume.Y+volume.H)
	}
	if upNext.Y > 1880*0.6 {
		t.Fatalf("the panel starts at %.0f, far below the middle of a 1880 tall window", upNext.Y)
	}
	if span := related.X + related.W - upNext.X; span < 900 {
		t.Fatalf("the panel's tabs span %.0f of a 1080 wide window, want the full width", span)
	}
}

func TestNowPlayingGrowsWithALargeWindow(t *testing.T) {
	measure := func(w, h int) (controls, play, side, panel float32) {
		a := newTestApp(t)
		a.queue.restore(playstate.State{Items: tracks("a", "b"), Index: 0, RecStart: -1})
		a.current.Set(a.queue.current())
		tt := newTester(t, a.view, float32(w), float32(h))
		tt.Frame()
		a.openPlayer(tabQueue, false)
		for range 5 {
			tt.Frame()
		}
		tt.Advance(2 * time.Second)
		tt.Frame()
		position, ok := tt.Find("Position")
		if !ok {
			t.Fatalf("no seek bar at %dx%d: %q", w, h, tt.Texts())
		}
		button, ok := tt.Find("Play")
		if !ok {
			t.Fatalf("no play button at %dx%d: %q", w, h, tt.Texts())
		}
		shuffle, ok := tt.Find("Shuffle")
		if !ok {
			t.Fatalf("no shuffle button at %dx%d: %q", w, h, tt.Texts())
		}
		upNext, _ := tt.Find("Up next")
		related, _ := tt.Find("Related")
		return position.W, button.H, shuffle.H, related.X + related.W - upNext.X
	}
	if controls, play, side, _ := measure(1000, 800); controls != 280 || play != 72 || side != 48 {
		t.Fatalf("a medium window's seek bar is %.0f wide, its play button %.0f and shuffle %.0f tall, want them unchanged at 280, 72 and 48", controls, play, side)
	}
	controls, play, side, panel := measure(1920, 1045)
	if controls < 480 {
		t.Fatalf("a full HD window's seek bar is %.0f wide: the artwork and controls did not grow", controls)
	}
	if play != 72 || side != 56 {
		t.Fatalf("a full HD window's play button is %.0f and shuffle %.0f tall, want play kept at 72 and the buttons beside it at 56", play, side)
	}
	if panel < 560 {
		t.Fatalf("a full HD window's side panel tabs span %.0f: the panel did not grow", panel)
	}
}

func TestNowPlayingArtworkStaysBesideTheNavigationRail(t *testing.T) {
	a := newTestApp(t)
	a.queue.restore(playstate.State{Items: tracks("a", "b"), Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	tt := newTester(t, a.view, 1200, 1040)
	tt.Frame()
	a.openPlayer(tabQueue, false)
	for range 5 {
		tt.Frame()
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	closePlayer, ok := tt.Find("Close the player")
	if !ok {
		t.Fatalf("Now Playing did not open: %q", tt.Texts())
	}
	title, ok := tt.Find("Track a")
	if !ok {
		t.Fatalf("no title under the artwork: %q", tt.Texts())
	}
	if title.X < closePlayer.X {
		t.Fatalf("the artwork and its title start at %.0f, left of Now Playing's own edge at %.0f, under the navigation rail", title.X, closePlayer.X)
	}
}
