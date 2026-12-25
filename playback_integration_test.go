package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	"pgregory.net/rapid"

	"github.com/elianiva/meiro/internal/artwork"
	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/history"
	"github.com/elianiva/meiro/internal/offline"
	"github.com/elianiva/meiro/internal/playstate"
	"github.com/elianiva/meiro/internal/settings"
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
	return slices.Contains(r.ids, videoID)
}

func playbackApp(t testing.TB) (*app, *resolved) {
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

type playbackRapidTB struct {
	*testing.T
	cleanups []func()
}

func (r *playbackRapidTB) Cleanup(f func()) { r.cleanups = append(r.cleanups, f) }
func (r *playbackRapidTB) done() {
	for i := len(r.cleanups) - 1; i >= 0; i-- {
		r.cleanups[i]()
	}
	r.cleanups = nil
	clear(testM3Active)
	testM3Springs.m = nil
}

func playbackCheck(tb *testing.T, prop func(*rapid.T, *playbackRapidTB)) {
	rapid.Check(tb, func(t *rapid.T) {
		r := &playbackRapidTB{T: tb}
		defer r.done()
		prop(t, r)
	})
}

func playbackExpect(t rapid.TB, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}

func playbackClick(t rapid.TB, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("clicking %q: %v: %q", label, err, tt.Texts())
	}
}

func playbackFind(t rapid.TB, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	e, ok := tt.Find(label)
	if !ok {
		t.Fatalf("%q not found: %q", label, tt.Texts())
	}
	return e
}

func playbackCenter(e ui.Rect) ui.Point {
	return ui.Point{X: e.X + e.W/2, Y: e.Y + e.H/2}
}

func playbackTone(t testing.TB, seconds int) string {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	tone := filepath.Join(t.TempDir(), "tone.wav")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=duration="+strconv.Itoa(seconds), tone).CombinedOutput(); err != nil {
		t.Fatalf("making a tone: %v: %s", err, out)
	}
	return tone
}

func playbackQueuePanel(t testing.TB, a *app) *ui.Tester {
	t.Helper()
	a.nowPlaying.open.Set(true)
	a.nowPlaying.queueOnly.Set(true)
	a.nowPlaying.playerShown = true
	return newTester(t, panelView(a), 1000, 700)
}

func playbackOpenPlayer(t testing.TB, width, height float32) *ui.Tester {
	t.Helper()
	a := newTestApp(t)
	a.queue.restore(playstate.State{Items: tracks("a", "b"), Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	tt := newTester(t, a.view, width, height)
	tt.Frame()
	a.openPlayer(tabQueue, false)
	for range 5 {
		tt.Frame()
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	return tt
}

func playbackSignedIn(transport playbackRoundTrip) *session {
	auth, _ := youtube.NewCookieAuth("SAPISID=test", youtube.CookieOptions{})
	return &session{client: youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: transport}})}
}

func TestPlaybackVolumeGain(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		volume := rapid.Float64Range(0, 100).Draw(t, "volume")
		loudness := rapid.Float64Range(-30, 30).Draw(t, "loudness")
		normalize := rapid.Bool().Draw(t, "normalize")
		logVolume := rapid.Bool().Draw(t, "log")
		level := volume / 100
		if logVolume {
			level = (math.Pow(10, 3*volume/100) - 1) / (1000 - 1)
		}
		gain := 1.0
		if normalize {
			gain = math.Pow(10, -loudness/20)
		}
		want := min(max(level*gain, 0), 1)
		if got := playbackVolume(volume, loudness, normalize, logVolume); math.Abs(got-want) > 1e-12 {
			t.Fatalf("playbackVolume(%v, %v, %v, %v) = %v, want %v", volume, loudness, normalize, logVolume, got, want)
		}
	})
}

func TestLoudnessGainAdjustsPlayerVolumeNotUserVolume(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		volume, loudness := float64(rapid.IntRange(0, 100).Draw(t, "volume")), float64(rapid.IntRange(-30, 30).Draw(t, "loudness"))
		volume = max(volume-float64(rapid.IntRange(0, 9).Draw(t, "tenths"))/10, 0)
		logVolume := rapid.Bool().Draw(t, "log")
		a, _ := playbackApp(r)
		a.settings.LogVolume = logVolume
		a.current.Set(tracks("song")[0])
		a.loudnessMap.Put("song", youtube.Loudness{LoudnessDB: loudness})
		a.setVolume(volume)
		level := volume / 100
		if logVolume {
			level = (math.Pow(10, 3*volume/100) - 1) / (1000 - 1)
		}
		near := func(got, want float64) bool { return math.Abs(got-want) <= 1e-9 }
		a.applyLoudness()
		playbackExpect(t, near(a.player.Volume(), level) && a.loudness == loudness && a.loudnessOK.Peek() && a.volume == volume && a.settings.Volume == volume, "loaded: player=%v want=%v known=%v value=%v user=%v/%v", a.player.Volume(), level, a.loudnessOK.Peek(), a.loudness, a.volume, a.settings.Volume)
		a.setNormalizeLoudness(true)
		want := min(level*math.Pow(10, -loudness/20), 1)
		playbackExpect(t, near(a.player.Volume(), want) && a.volume == volume && a.settings.Volume == volume, "normalized: player=%v want=%v user=%v/%v", a.player.Volume(), want, a.volume, a.settings.Volume)
		a.setNormalizeLoudness(false)
		playbackExpect(t, near(a.player.Volume(), level), "disabled: player=%v want=%v", a.player.Volume(), level)
		a.enterTrack(tracks("next")[0], true)
		playbackExpect(t, a.loudness == 0 && !a.loudnessOK.Peek(), "loudness carried %v known=%v", a.loudness, a.loudnessOK.Peek())
	})
}

func TestSavedVolumeSurvivesARestart(tb *testing.T) {
	path := filepath.Join(tb.TempDir(), "settings.json")
	playbackCheck(tb, func(t *rapid.T, r *playbackRapidTB) {
		volume := float64(rapid.IntRange(0, 100).Filter(func(v int) bool { return float64(v) != settings.Defaults().Volume }).Draw(t, "volume"))
		a, _ := playbackApp(r)
		a.saver.Path = path
		a.current.Set(tracks("song")[0])
		a.setVolume(volume)
		a.saveSettings()
		a.saver.Wait()
		restarted, _ := playbackApp(r)
		restarted.saver.Path = path
		// Background work finishes after the first frame, as at launch,
		// so no sync puts the volume into the slider before it is made.
		restarted.run = func(func()) {}
		restarted.settings = settings.Load(path)
		restarted.restoreVolume()
		restarted.current.Set(tracks("song")[0])
		tt := newTester(r, restarted.view, 1300, 760)
		playbackFind(t, tt, "Volume")
		restarted.saver.Wait()
		saved := settings.Load(path).Volume
		playbackExpect(t, restarted.volume == volume && restarted.vol.Peek() == volume && saved == volume, "restart with %v: volume %v, slider %v, saved %v", volume, restarted.volume, restarted.vol.Peek(), saved)
	})
}

func TestQueueAdvancePreviousAndRepeat(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		names := []string{"a", "b", "c", "d", "e", "f"}
		n := rapid.IntRange(1, len(names)).Draw(t, "tracks")
		q := tracks(names[:n]...)
		start := rapid.IntRange(0, n-1).Draw(t, "start")
		mode := repeatMode(rapid.IntRange(0, 2).Draw(t, "repeat"))
		actions := rapid.SliceOfN(rapid.SampledFrom([]string{"next", "previous", "repeat"}), 0, 8).Draw(t, "actions")
		a, res := playbackApp(r)
		a.repeat.Set(mode)
		a.play(q[start], q)
		index := start
		check := func() {
			playbackExpect(t, a.queue.index() == index && a.current.Peek().VideoID == q[index].VideoID && a.repeat.Peek() == mode && res.asked(q[index].VideoID), "playing %q at %d repeat %d; want %q at %d repeat %d", a.current.Peek().VideoID, a.queue.index(), a.repeat.Peek(), q[index].VideoID, index, mode)
		}
		check()
		for _, action := range actions {
			switch action {
			case "next":
				gen := a.stream.gen
				a.trackEnded()
				switch {
				case mode == repeatTrack:
					playbackExpect(t, a.stream.gen != gen, "repeating the track did not restart it")
				case index+1 < n:
					index++
				case mode == repeatQueue:
					index = 0
				}
			case "previous":
				a.previous()
				index = max(index-1, 0)
			case "repeat":
				a.cycleRepeat()
				mode = (mode + 1) % (repeatTrack + 1)
			}
			check()
		}
	})
}

func TestShuffleRoundTrip(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		names := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
		n := rapid.IntRange(2, len(names)).Draw(t, "tracks")
		items := tracks(names[:n]...)
		start := rapid.IntRange(0, n-1).Draw(t, "start")
		q := newQueue()
		q.replace(items[start], items, start, "Album")
		original := ids(q.items())
		q.shuffleQueue()
		playbackExpect(t, q.current().VideoID == original[start] && q.index() == 0, "shuffle left %q at %d, want %q at 0", q.current().VideoID, q.index(), original[start])
		want, got := slices.Clone(original), ids(q.items())
		slices.Sort(want)
		slices.Sort(got)
		playbackExpect(t, slices.Equal(got, want), "shuffle left %v, want a permutation of %v", got, want)
		q.restoreQueue()
		playbackExpect(t, slices.Equal(ids(q.items()), original) && q.index() == start, "unshuffle left %v at %d, want %v at %d", ids(q.items()), q.index(), original, start)
	})
}

func TestUnplayableTrackShowsAReadableReason(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"yt-dlp could not resolve the audio: Video unavailable. This video is not available in your country", "This track is not available in your region."},
		{"yt-dlp could not resolve the audio: Sign in to confirm your age. This video may be inappropriate for some users.", "This track is age-restricted. Sign in to play it."},
		{"yt-dlp could not resolve the audio: Sign in to confirm you\u2019re not a bot", "YouTube wants you to sign in before it plays this track."},
		{"yt-dlp could not resolve the audio: Private video. Sign in if you've been granted access", "This track is private."},
		{"yt-dlp could not resolve the audio: This video has been removed by the uploader", "This track is no longer available."},
		{"yt-dlp could not resolve the audio: Unable to download webpage: Temporary failure in name resolution", "Could not reach YouTube. Check your connection."},
		{"yt-dlp could not resolve the audio: [youtube] M2cckDmNLMI: Requested format is not available. Use --list-formats for a list of available formats", "YouTube did not offer audio for this track. Try again later, or update Meiro."},
		{"context deadline exceeded", "Could not reach YouTube. Check your connection."},
		{"yt-dlp could not resolve the audio: something new", "This track could not be played: yt-dlp could not resolve the audio: something new"},
	}
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		c := rapid.SampledFrom(cases).Draw(t, "error")
		a, res := playbackApp(r)
		res.err["bad"] = errors.New(c.raw)
		tt := newTester(r, a.view, 1000, 700)
		a.play(tracks("bad")[0], nil)
		tt.Frame()
		playbackExpect(t, a.playErr.Peek() == c.want && !a.loading() && tt.HasText(c.want) && a.rawPlayErr == c.raw && len(a.history.Peek()) == 0, "%q: playErr=%q loading=%v shown=%v raw=%q history=%d want %q", c.raw, a.playErr.Peek(), a.loading(), tt.HasText(c.want), a.rawPlayErr, len(a.history.Peek()), c.want)
	})
}

func TestAPlaybackFailureRetriesOnPlay(t *testing.T) {
	a, res := playbackApp(t)
	res.err["bad"] = errors.New("Video unavailable")
	a.play(tracks("bad")[0], nil)
	delete(res.err, "bad")
	a.togglePlay()
	playbackExpect(t, res.count("bad") == 2 && a.playErr.Peek() == "", "retry resolved %d times with playErr %q", res.count("bad"), a.playErr.Peek())
}

func TestSkippingStopsAndPlayedTrackResetsRun(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		n := rapid.IntRange(5, 12).Draw(t, "tracks")
		names := []string{"t0", "t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9", "t10", "t11"}[:n]
		q := tracks(names...)
		failing := rapid.SliceOfN(rapid.Bool(), n, n).Draw(t, "failures")
		failing[n-1] = false
		start := rapid.IntRange(0, n-1).Draw(t, "start")
		a, res := playbackApp(r)
		for i, fail := range failing {
			if fail {
				res.err[q[i].VideoID] = errors.New("Video unavailable")
			}
		}
		runFrom := func(from int) (int, int) {
			i, run := from, 0
			for failing[i] && run < maxSkips && i+1 < n {
				run++
				i++
			}
			return i, run
		}
		check := func(from int) int {
			i, run := runFrom(from)
			wantErr := ""
			if failing[i] {
				wantErr = "This track is no longer available."
			}
			playbackExpect(t, a.current.Peek().VideoID == q[i].VideoID && a.queue.index() == i && a.playErr.Peek() == wantErr, "from %d: playing %q at %d err=%q, want %q at %d err=%q", from, a.current.Peek().VideoID, a.queue.index(), a.playErr.Peek(), q[i].VideoID, i, wantErr)
			playbackExpect(t, run == 0 || strings.Contains(a.notice, "Skipped "+q[max(i-1, 0)].Title), "from %d: notice %q does not name skipped", from, a.notice)
			playbackExpect(t, !slices.ContainsFunc(a.history.Peek(), func(e history.Entry) bool { j := slices.Index(names, e.VideoID); return j >= 0 && failing[j] }), "a skipped track was recorded: %v", a.history.Peek())
			return i
		}
		a.play(q[start], q)
		check(start)
		fresh := rapid.IntRange(0, n-1).Draw(t, "fresh")
		if failing[fresh] {
			fresh = n - 1
		}
		a.playVideoID(q[fresh].VideoID)
		j := check(fresh)
		if j+1 < n {
			a.advance()
			check(j + 1)
		}
	})
}

func TestFormatUnavailableOffersHelpForTheBuild(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		full := rapid.Bool().Draw(t, "full")
		a, res := playbackApp(r)
		a.bundled = func(string) bool { return full }
		res.err["b"] = errors.New("yt-dlp could not resolve the audio: Requested format is not available")
		tt := newTester(r, a.view, 1000, 700)
		q := tracks("a", "b", "c")
		a.play(q[1], q)
		a.sync()
		tt.Frame()
		playbackClick(t, tt, "Learn more")
		tt.Frame()
		want := "You use the minimal build"
		if full {
			want = "You use the full build"
		}
		playbackExpect(t, tt.HasText(want), "full=%v: dialog lacks %q: %q", full, want, tt.Texts())
	})
}

func TestLoudnessLookupFailureDoesNotBlockPlayback(t *testing.T) {
	a, res := playbackApp(t)
	a.settings.NormalizeLoudness = true
	a.account.session.Set(playbackSignedIn(playbackRoundTrip(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("metadata unavailable")
	})))
	a.play(tracks("song")[0], tracks("song"))
	playbackExpect(t, res.asked("song") && a.playErr.Peek() == "", "asked=%v error=%q", res.asked("song"), a.playErr.Peek())
}

func TestLoudnessSurvivesTheStreamResolving(t *testing.T) {
	a, _ := playbackApp(t)
	a.settings.NormalizeLoudness = true
	a.account.session.Set(playbackSignedIn(playbackRoundTrip(func(*http.Request) (*http.Response, error) {
		body := `{"playerConfig":{"audioConfig":{"loudnessDb":6}}}`
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})))
	want := playbackVolume(a.volume, 6, true, false)
	check := func(label string) {
		playbackExpect(t, a.loudnessOK.Peek() && math.Abs(a.player.Volume()-want) <= 1e-9, "%s: known=%v volume=%v want %v", label, a.loudnessOK.Peek(), a.player.Volume(), want)
	}
	a.play(tracks("song")[0], tracks("song"))
	check("first play")
	a.play(tracks("song")[0], tracks("song"))
	check("replay")
}

func TestVolumeAndMutePersistToSettings(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		a, _ := playbackApp(r)
		raw := float64(rapid.IntRange(-40, 500).Draw(t, "raw volume"))
		v := min(max(raw, 0), 100)
		a.setVolume(raw)
		playbackExpect(t, a.volume == v && a.settings.Volume == v && math.Abs(a.player.Volume()-v/100) <= 1e-9, "setVolume(%v): volume=%v settings=%v player=%v", raw, a.volume, a.settings.Volume, a.player.Volume())
		if v == 0 {
			v = 37
		}
		a.setVolume(v)
		a.volume = v
		a.muted.Set(0)
		a.toggleMute()
		a.toggleMute()
		playbackExpect(t, a.volume == v && a.settings.Volume == v && math.Abs(a.player.Volume()-v/100) <= 1e-9, "mute/unmute: volume=%v settings=%v player=%v, want %v", a.volume, a.settings.Volume, a.player.Volume(), v)
		a.setVolume(0)
		a.toggleMute()
		playbackExpect(t, a.volume == v && a.settings.Volume == v && math.Abs(a.player.Volume()-v/100) <= 1e-9, "unmuting after 0 restored %v, want %v", a.settings.Volume, v)
	})
}

func TestQueueInsertPreservesCurrent(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		names := []string{"a", "b", "c", "d", "e", "f"}
		n := rapid.IntRange(1, len(names)).Draw(t, "tracks")
		items := tracks(names[:n]...)
		start := rapid.IntRange(0, n-1).Draw(t, "start")
		target := rapid.IntRange(0, n-1).Draw(t, "target")
		playNext := rapid.Bool().Draw(t, "play next")
		position := n
		if playNext {
			position = start + 1
		}
		q := newQueue()
		q.replace(items[start], items, start, "Album")
		want := slices.Insert(ids(items), position, items[target].VideoID)
		pos := q.insert(items[target], playNext, false)
		playbackExpect(t, slices.Equal(ids(q.items()), want) && q.index() == start && pos == position, "insert(playNext=%v) = %v at %d, want %v at %d", playNext, ids(q.items()), q.index(), want, start)
		next, ok := q.next(false, repeatOff)
		wantNext := ""
		if playNext {
			wantNext = items[target].VideoID
		}
		playbackExpect(t, q.playNext() == wantNext && (!playNext || ok && next == start+1), "playNext=%q next=%d %v", q.playNext(), next, ok)
	})
}

func TestEnqueueOnAnIdleAppStartsPlaying(t *testing.T) {
	a, res := playbackApp(t)
	a.enqueue(tracks("solo")[0], false)
	playbackExpect(t, a.current.Peek().VideoID == "solo" && res.asked("solo"), "current=%q asked=%v", a.current.Peek().VideoID, res.asked("solo"))
}

func TestQueueEditsPreserveCurrent(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		n := rapid.IntRange(2, 7).Draw(t, "tracks")
		items := tracks([]string{"t0", "t1", "t2", "t3", "t4", "t5", "t6"}[:n]...)
		start := rapid.IntRange(0, n-1).Draw(t, "start")
		q := newQueue()
		q.replace(items[start], items, start, "Album")
		current := items[start].VideoID
		check := func(want []string, index int) {
			playbackExpect(t, slices.Equal(ids(q.items()), want) && q.index() == index && q.current().VideoID == current, "items=%v index=%d current=%q, want %v at %d", ids(q.items()), q.index(), q.current().VideoID, want, index)
		}
		want := ids(q.items())
		playbackExpect(t, !q.remove(start) && slices.Equal(ids(q.items()), want), "removed the current row")
		index := start
		if target := rapid.IntRange(0, len(want)-1).Draw(t, "remove"); target != index {
			want = slices.Delete(slices.Clone(want), target, target+1)
			if target < index {
				index--
			}
			playbackExpect(t, q.remove(target), "remove(%d) returned false", target)
		}
		check(want, index)
		total := len(want)
		selected := rapid.SliceOfNDistinct(rapid.IntRange(0, total-1), 1, min(total, 3), func(i int) int { return i }).Draw(t, "selected")
		to := rapid.IntRange(0, total).Draw(t, "to")
		moved := map[string]bool{}
		for _, idx := range selected {
			moved[want[idx]] = true
		}
		moving := slices.DeleteFunc(slices.Clone(want), func(id string) bool { return !moved[id] })
		rest := slices.DeleteFunc(slices.Clone(want), func(id string) bool { return moved[id] })
		insert := slices.IndexFunc(rest, func(id string) bool { return slices.Index(want, id) >= to })
		if insert < 0 {
			insert = len(rest)
		}
		expected := slices.Insert(rest, insert, moving...)
		playbackExpect(t, q.moveRows(selected, to), "moveRows(%v, %d) returned false", selected, to)
		index = slices.Index(expected, current)
		check(expected, index)
		q.clearUpcoming()
		check(expected[:index+1], index)
		before := slices.Clone(ids(q.items()))
		playbackExpect(t, !q.clearUpcoming() && !q.remove(-1) && !q.remove(q.len()) && !q.moveRows([]int{q.rows()}, 0) && slices.Equal(ids(q.items()), before), "edge edits changed %v from %v", ids(q.items()), before)
		empty := newQueue()
		playbackExpect(t, !empty.remove(0) && !empty.shift(0, 1) && !empty.moveRows([]int{0}, 0) && !empty.clearUpcoming(), "edited an empty queue")
	})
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
	notices := &shownNotices{}
	a.notices = notices
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	playbackExpect(t, slices.Equal(notices.shown, []string{"a"}) && notices.dismissed == 0, "in background: shown %v dismissed %d", notices.shown, notices.dismissed)
	notices.front = true
	a.trackEnded()
	playbackExpect(t, a.current.Peek().VideoID == "b" && slices.Equal(notices.shown, []string{"a"}) && notices.dismissed == 1, "in front: playing %q shown %v dismissed %d", a.current.Peek().VideoID, notices.shown, notices.dismissed)
	notices.front = false
	a.trackEnded()
	playbackExpect(t, a.current.Peek().VideoID == "c" && slices.Equal(notices.shown, []string{"a", "c"}) && notices.dismissed == 1, "background: playing %q shown %v dismissed %d", a.current.Peek().VideoID, notices.shown, notices.dismissed)
}

func TestTrackNotificationLooksAtTheFrontWindowOnceItsCoverArrives(t *testing.T) {
	a, _ := playbackApp(t)
	if !a.notificationArtworkNeeded() {
		t.Skip("macOS presents playback in the notch or menu bar")
	}
	a.settings.NotifyTrack = true
	notices := &shownNotices{}
	a.notices = notices
	var asked []string
	a.thumbs = artwork.New(&http.Client{Transport: artworkTransport(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		if r.URL.String() == "https://img.test/b=w96-h96" {
			if notices.front {
				t.Error("Meiro was in front before the second cover was asked for")
			}
			notices.front = true
		}
		return redArt{}.RoundTrip(r)
	})}, func() {})
	t.Cleanup(a.thumbs.Close)
	q := tracks("a", "b")
	for i := range q {
		q[i].Thumbnail = "https://img.test/" + q[i].VideoID + "=w544-h544"
	}
	a.play(q[0], q)
	playbackExpect(t, slices.Equal(notices.shown, []string{"a"}) && notices.covers == 1, "background: shown %v covers=%d", notices.shown, notices.covers)
	a.trackEnded()
	playbackExpect(t, slices.Contains(asked, "https://img.test/b=w96-h96"), "second track's cover never asked for: %v", asked)
	playbackExpect(t, a.current.Peek().VideoID == "b" && slices.Equal(notices.shown, []string{"a"}) && notices.dismissed == 1, "focused during download: playing %q shown %v dismissed %d", a.current.Peek().VideoID, notices.shown, notices.dismissed)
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
	if got := a.history.Peek(); got[0].VideoID != "a" || got[1].VideoID != "a" {
		t.Fatalf("history = %+v, want two plays of the same track", got)
	}
	a.historyWriter.Wait()
	playbackExpect(t, len(history.Read(a.historyPath)) == 2, "saved history has %d plays, want 2", len(history.Read(a.historyPath)))
}

func TestLoudnessIsFetchedWhileTheStreamResolves(t *testing.T) {
	a, _ := playbackApp(t)
	a.settings.NormalizeLoudness = true
	a.volume = 50
	a.player.SetVolume(a.volume / 100)
	resolving := make(chan struct{})
	a.account.session.Set(playbackSignedIn(playbackRoundTrip(func(req *http.Request) (*http.Response, error) {
		select {
		case <-resolving:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
		body := `{"playerConfig":{"audioConfig":{"loudnessDb":6}}}`
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})))
	urls := a.streams
	a.streams = audio.NewURLs(func(ctx context.Context, videoID string) (string, time.Duration, error) {
		close(resolving)
		return urls.Get(ctx, videoID)
	})
	a.play(tracks("song")[0], tracks("song"))
	want := playbackVolume(50, 6, true, false)
	playbackExpect(t, a.loudnessOK.Peek() && math.Abs(a.player.Volume()-want) <= 1e-9, "after playing: known=%v volume=%v want %v", a.loudnessOK.Peek(), a.player.Volume(), want)
}

type playbackRoundTrip func(*http.Request) (*http.Response, error)

func (roundTrip playbackRoundTrip) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
}

func TestSignedInPlaybackReportsHistoryOnlyAfterAudioStarts(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		id := fmt.Sprintf("song-%d", rapid.IntRange(0, 999).Draw(t, "id"))
		a, res := playbackApp(r)
		var reports atomic.Int32
		a.account.session.Set(playbackSignedIn(playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
			get := request.Method == http.MethodGet
			if get {
				reports.Add(1)
			}
			body := ""
			if !get {
				body = fmt.Sprintf(`{"playbackTracking":{"videostatsPlaybackUrl":{"baseUrl":"https://s.youtube.com/api/stats/playback?docid=%s"}}}`, id)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})))
		res.err["unavailable"] = errors.New("Requested format is not available")
		a.play(tracks("unavailable")[0], nil)
		playbackExpect(t, reports.Load() == 0 && len(a.history.Peek()) == 0, "failed playback reported=%d history=%d", reports.Load(), len(a.history.Peek()))
		item := tracks(id)[0]
		a.queue.replace(item, []youtube.MusicItem{item}, 0, "")
		a.current.Set(item)
		a.audioStarted(item, resolvedAudio{fromCache: true}, 0, true, nil)
		playbackExpect(t, reports.Load() == 1 && len(a.history.Peek()) == 1 && a.history.Peek()[0].VideoID == id, "started playback reports=%d history=%v", reports.Load(), a.history.Peek())
	})
}

func TestAutoPlayAppendsReturnedRecommendations(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		n := rapid.IntRange(0, 5).Draw(t, "recommendations")
		recs := []string{"rec-0", "rec-1", "rec-2", "rec-3", "rec-4"}[:n]
		want := append([]string{"chosen"}, recs...)
		entries := make([]string, len(recs))
		for i, id := range recs {
			entries[i] = fmt.Sprintf(`{"playlistPanelVideoRenderer":{"videoId":%q,"title":{"runs":[{"text":%q}]}}}`, id, "Title "+id)
		}
		body := `{"contents":{"playlistPanelRenderer":{"contents":[` + strings.Join(entries, ",") + `]}}}`
		var requests atomic.Int32
		a, _ := playbackApp(r)
		a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
			requests.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})}})
		a.settings.AutoPlay = true
		q := tracks("chosen")
		a.queue.replace(q[0], q, 0, "")
		a.current.Set(q[0])
		a.resetUpNext(youtube.UpNextOptions{VideoID: "chosen"})
		a.ensureUpNext()
		wantBoundary := noRecommendations + min(n, 1)*2
		playbackExpect(t, requests.Load() == 1 && !a.upNext.load.busy() && a.queue.recStart() == wantBoundary && a.upNext.err.Peek() == "" && slices.Equal(ids(a.queue.items()), want), "requests=%d busy=%v boundary=%d err=%q queue=%v want %v", requests.Load(), a.upNext.load.busy(), a.queue.recStart(), a.upNext.err.Peek(), ids(a.queue.items()), want)
	})
}

func TestAutoPlayRetriesWhenChosenQueueRunsOut(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		names := []string{"chosen-0", "chosen-1", "chosen-2", "chosen-3"}
		n := rapid.IntRange(2, len(names)).Draw(t, "chosen")
		q := tracks(names[:n]...)
		var requests atomic.Int32
		var freshMix atomic.Bool
		a, _ := playbackApp(r)
		a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
			count := requests.Add(1)
			response := `{"contents":{"playlistPanelRenderer":{"contents":[]}}}`
			if count == 2 {
				body, _ := io.ReadAll(request.Body)
				freshMix.Store(strings.Contains(string(body), `"playlistId":"RDAMVM`+names[n-1]+`"`) && !strings.Contains(string(body), `"playlistIndex"`))
				response = `{"contents":{"playlistPanelRenderer":{"contents":[{"playlistPanelVideoRenderer":{"videoId":"recommended","title":{"runs":[{"text":"Recommended track"}]}}}]}}}`
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(response)), Request: request}, nil
		})}})
		a.settings.AutoPlay = true
		a.queue.replace(q[0], q, 0, "")
		a.current.Set(q[0])
		index := 0
		a.resetUpNext(youtube.UpNextOptions{VideoID: q[0].VideoID, PlaylistID: "PLchosen", PlaylistIndex: &index})
		a.ensureUpNext()
		playbackExpect(t, requests.Load() == 1 && a.queue.len() == n, "initial fetch: requests=%d queue=%v", requests.Load(), ids(a.queue.items()))
		a.queue.moveTo(n - 1)
		a.current.Set(q[n-1])
		a.ensureUpNext()
		playbackExpect(t, requests.Load() == 2 && freshMix.Load() && !a.upNext.load.busy() && slices.Equal(ids(a.queue.items()), append(slices.Clone(names[:n]), "recommended")), "retry: requests=%d fresh=%v busy=%v queue=%v", requests.Load(), freshMix.Load(), a.upNext.load.busy(), ids(a.queue.items()))
	})
}

func TestAutoPlayStopsWhenEveryRecommendationIsDisliked(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		k := rapid.IntRange(1, 4).Draw(t, "disliked")
		var requests atomic.Int32
		a, _ := playbackApp(r)
		a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
			count := int(requests.Add(1))
			body := `{"contents":{"playlistPanelRenderer":{"contents":[],"continuations":[{"nextContinuationData":{"continuation":"disliked-1"}}]}}}`
			if count > 1 {
				item := fmt.Sprintf(`{"playlistPanelVideoRenderer":{"videoId":"disliked-%d","title":{"runs":[{"text":"Disliked %d"}]},"menu":{"menuRenderer":{"topLevelButtons":[{"likeButtonRenderer":{"likeStatus":"DISLIKE"}}]}}}}`, count-1, count-1)
				cont := ""
				if count <= k {
					cont = fmt.Sprintf(`,"continuations":[{"nextContinuationData":{"continuation":"disliked-%d"}}]`, count)
				}
				body = fmt.Sprintf(`{"contents":{"playlistPanelContinuation":{"contents":[%s]%s}}}`, item, cont)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
		})}})
		a.settings.AutoPlay, a.settings.AutoSkipDisliked = true, true
		q := tracks("chosen")
		a.queue.replace(q[0], q, 0, "")
		a.current.Set(q[0])
		a.resetUpNext(youtube.UpNextOptions{VideoID: "chosen"})
		a.ensureUpNext()
		playbackExpect(t, requests.Load() == 1 && a.upNext.token == "disliked-1", "initial recommendations: requests=%d token=%q", requests.Load(), a.upNext.token)
		a.upNext.waiting = true
		a.ensureUpNext()
		want := append([]string{"chosen"}, []string{"disliked-1", "disliked-2", "disliked-3", "disliked-4"}[:k]...)
		playbackExpect(t, requests.Load() == int32(k+1) && !a.upNext.waiting && !a.upNext.load.busy() && slices.Equal(ids(a.queue.items()), want) && !a.player.Playing() && a.notice == "Playback stopped because every remaining track is disliked", "requests=%d waiting=%v busy=%v queue=%v want=%v playing=%v notice=%q", requests.Load(), a.upNext.waiting, a.upNext.load.busy(), ids(a.queue.items()), want, a.player.Playing(), a.notice)
	})
}

func TestExpiredRestoredPlaylistAllowsAutoPlay(t *testing.T) {
	a, _ := playbackApp(t)
	var continuations, recommendations int
	a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
		asked, _ := io.ReadAll(request.Body)
		status, body := http.StatusOK, `{"contents":{"playlistPanelRenderer":{"contents":[{"playlistPanelVideoRenderer":{"videoId":"recommended","title":{"runs":[{"text":"Recommended track"}]}}}]}}}`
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
	writer := playstate.Writer{Path: path}
	writer.Save(playstate.State{Items: tracks("first", "last"), Index: 0, RecStart: -1, PlaylistMore: "expired"})
	writer.Wait()
	a.settings.AutoPlay = true
	a.restorePlayback(path)
	tt := newTester(t, a.view, 1000, 700)
	playbackClick(t, tt, "Play")
	playbackExpect(t, a.queue.playlistMore() == "" && continuations == 1 && recommendations == 1 && a.queue.recStart() == 2, "token=%q browse=%d next=%d queue=%v", a.queue.playlistMore(), continuations, recommendations, ids(a.queue.items()))
	playbackClick(t, tt, "Next")
	playbackExpect(t, continuations == 1 && a.current.Peek().VideoID == "last", "browse=%d current=%q", continuations, a.current.Peek().VideoID)
	a.persistPlayback()
	a.playSave.writer.Wait()
	playbackExpect(t, playstate.Load(path).PlaylistMore == "", "expired continuation was persisted again")
}

func TestPlayingATrackThroughToTheEnd(t *testing.T) {
	a, _ := tonesApp(t, 1)
	q := tracks("a", "b")
	a.play(q[0], q)
	deadline, heard := time.Now().Add(15*time.Second), map[string]bool{}
	for time.Now().Before(deadline) && (a.queue.index() != 1 || !heard["b"] || a.player.Active()) {
		a.update(a.poll)
		if a.player.Position() > 0 {
			heard[a.current.Peek().VideoID] = true
		}
		time.Sleep(10 * time.Millisecond)
	}
	playbackExpect(t, a.queue.index() == 1 && heard["a"] && heard["b"] && !a.player.Active(), "heard %v, index %d, active %v", heard, a.queue.index(), a.player.Active())
	playbackExpect(t, a.playErr.Peek() == "", "playErr = %q", a.playErr.Peek())
	playbackExpect(t, len(a.history.Peek()) == 2 && a.history.Peek()[0].VideoID == "a" && a.history.Peek()[1].VideoID == "b", "history = %+v", a.history.Peek())
	a.togglePlay()
	waitPlaying := time.Now().Add(5 * time.Second)
	for !a.player.Playing() && time.Now().Before(waitPlaying) {
		a.update(a.poll)
		time.Sleep(10 * time.Millisecond)
	}
	playbackExpect(t, a.player.Playing(), "play did not restart the ended track")
	a.togglePlay()
	playbackExpect(t, a.player.Paused(), "play did not pause a playing track")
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
	tone := playbackTone(t, 15)
	a, res := playbackApp(t)
	res.file = tone
	drain := deferredRunner(a)
	q := tracks("a", "b")
	a.play(q[0], q)
	drain()
	playbackExpect(t, a.player.Active(), "the track never reached the player")
	a.seek(3 * time.Second)
	playbackExpect(t, a.player.Position() <= 2*time.Second, "the player moved to %v on the main thread", a.player.Position())
	a.seek(9 * time.Second)
	drain()
	playbackExpect(t, a.player.Position() >= 2*time.Second && a.player.Position() < 8*time.Second, "position after first seek = %v", a.player.Position())
	drain()
	playbackExpect(t, a.player.Position() >= 8*time.Second, "position after second seek = %v", a.player.Position())
	a.player.Pause()
	a.total.Set(15 * time.Second)
	a.scrub = 9
	tt := newTester(t, a.view, 1280, 800)
	tt.Frame()
	tabTo(t, tt, "Position")
	tt.Key(0, ui.KeyHome)
	drain()
	playbackExpect(t, a.player.Position() <= time.Second, "Home left playback at %v", a.player.Position())
	tt.Key(0, ui.KeyRight)
	drain()
	playbackExpect(t, a.player.Position() >= 100*time.Millisecond && a.player.Position() <= time.Second, "Right sought to %v", a.player.Position())
}

func TestTheSeekBarNamesTheTimeUnderThePointer(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		length := rapid.IntRange(30, 3*3600).Draw(t, "length")
		// Past 0:00, which the elapsed time beside the bar shows.
		second := rapid.IntRange(1, length-1).Draw(t, "second")
		a := newTestApp(r)
		q := tracks("a", "b")
		a.queue.restore(playstate.State{Items: q, Index: 0, RecStart: -1})
		a.current.Set(q[0])
		a.total.Set(time.Duration(length) * time.Second)
		tt := newTester(r, a.view, 1280, 800)
		tt.Frame()
		bar := playbackFind(t, tt, "Position")
		// The track runs inside the slider's 10 DIP padding at each end; the
		// pointer goes to the middle of the second it names.
		const pad = 10
		x := bar.X + pad + (bar.W-2*pad)*(float32(second)+0.5)/float32(length)
		tt.MoveTo(ui.Point{X: x, Y: bar.Y + bar.H/2})
		tt.Advance(time.Second)
		want := fmt.Sprintf("%d:%02d", second/60, second%60)
		if second >= 3600 {
			want = fmt.Sprintf("%d:%02d:%02d", second/3600, second/60%60, second%60)
		}
		playbackExpect(t, tt.HasExactText(want), "pointer over second %d of %d: want %q among %q", second, length, want, tt.Texts())
	})
}

func TestACachedTrackPlaysWithoutResolving(t *testing.T) {
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mp4")
		_, _ = w.Write([]byte("audio"))
	}))
	defer media.Close()
	cache, _, err := audio.Open(t.TempDir(), 2)
	playbackExpect(t, err == nil, "open audio cache: %v", err)
	defer cache.Close()
	cache.Add("three", media.URL+"/three")
	waitFor(t, func() bool { _, ok := cache.Get("three"); return ok })
	a, res := playbackApp(t)
	a.replaceAudioCache(cache)
	a.play(tracks("three")[0], nil)
	playbackExpect(t, !res.asked("three"), "a cached track was resolved anyway")
	playbackExpect(t, a.current.Peek().VideoID == "three" && !a.stream.busy(), "current=%q resolving=%v", a.current.Peek().VideoID, a.stream.busy())
}

func TestABrokenStreamResumesFromItsPosition(t *testing.T) {
	tone := playbackTone(t, 30)
	expired := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "expired", http.StatusForbidden)
	}))
	defer expired.Close()
	a, res := playbackApp(t)
	sources := []string{expired.URL + "/a.m4a", tone}
	res.url = func(_ string, n int) (string, error) { return sources[min(n-1, 1)], nil }
	a.play(tracks("a")[0], nil)
	a.player.Seek(12 * time.Second)
	waitFor(t, func() bool { return a.player.Failure() != "" })
	waitFor(t, func() bool { a.update(a.poll); return a.player.Playing() && a.player.Failure() == "" })
	playbackExpect(t, res.count("a") == 2, "resolved %d times, want 2", res.count("a"))
	playbackExpect(t, a.player.Position() >= 12*time.Second && a.playErr.Peek() == "" && a.current.Peek().VideoID == "a", "position=%v playErr=%q current=%q", a.player.Position(), a.playErr.Peek(), a.current.Peek().VideoID)
}

func TestAPodcastEpisodeComesBackWhereItStopped(t *testing.T) {
	tone := playbackTone(t, 120)
	a, res := playbackApp(t)
	res.url = func(string, int) (string, error) { return tone, nil }
	a.playSave.writer.Path = filepath.Join(t.TempDir(), "playback.json")
	saved := a.playSave.writer.Path
	a.router.Push("/podcast/MPSPPLshow")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	playbackExpect(t, tt.HasText("Slow Talk") && tt.HasText("Episode One") && !tt.HasText("Shuffle"), "the show page reads %q", tt.Texts())
	playing := func(id string) func() bool {
		return func() bool { a.update(a.poll); return a.current.Peek().VideoID == id && a.player.Playing() }
	}
	playbackClick(t, tt, "Episode One")
	waitFor(t, playing("ep-1"))
	a.player.Seek(70 * time.Second)
	waitFor(t, func() bool { return a.player.Position() >= 70*time.Second })
	playbackClick(t, tt, "Episode Two")
	waitFor(t, playing("ep-2"))
	a.savePlayback(0)
	a.playSave.writer.Wait()
	episodes := playstate.Load(saved).Episodes
	playbackExpect(t, len(episodes) == 1 && episodes[0].VideoID == "ep-1" && episodes[0].Position >= 70*time.Second, "saved episodes = %v", episodes)
	playbackClick(t, tt, "Episode One")
	waitFor(t, playing("ep-1"))
	playbackExpect(t, a.player.Position() >= 70*time.Second, "episode one came back at %v", a.player.Position())
}

func TestEpisodesAndMusicPlayAtTheirOwnChosenSpeeds(t *testing.T) {
	tone := playbackTone(t, 120)
	a, res := playbackApp(t)
	res.url = func(string, int) (string, error) { return tone, nil }
	a.router.Push("/podcast/MPSPPLshow")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	playing := func(id string) func() bool {
		return func() bool { a.update(a.poll); return a.current.Peek().VideoID == id && a.player.Playing() }
	}
	chooseSpeed := func(from, to string) {
		for _, label := range []string{"Playback speed: " + from, "Playback speed", to} {
			tt.Frame()
			playbackClick(t, tt, label)
		}
		tt.Frame()
	}
	playbackClick(t, tt, "Episode One")
	waitFor(t, playing("ep-1"))
	a.player.Seek(70 * time.Second)
	waitFor(t, func() bool { return a.player.Position() >= 70*time.Second })
	chooseSpeed("1×", "2×")
	waitFor(t, func() bool { a.update(a.poll); return a.player.Speed() == 2 && a.player.Playing() })
	playbackExpect(t, a.current.Peek().VideoID == "ep-1" && a.player.Position() >= 70*time.Second && tt.HasText("Playback speed: 2×") && a.settings.PodcastSpeed == 2, "episode speed=%v position=%v speedText=%v setting=%v", a.player.Speed(), a.player.Position(), tt.HasText("Playback speed: 2×"), a.settings.PodcastSpeed)
	a.play(tracks("song")[0], nil)
	waitFor(t, playing("song"))
	playbackExpect(t, a.player.Speed() == 1, "a song plays at %v×", a.player.Speed())
	chooseSpeed("1×", "1.5×")
	waitFor(t, func() bool { a.update(a.poll); return a.player.Speed() == 1.5 && a.player.Playing() })
	playbackExpect(t, a.settings.MusicSpeed == 1.5 && a.settings.PodcastSpeed == 2, "music speed %v podcast speed %v", a.settings.MusicSpeed, a.settings.PodcastSpeed)
	playbackClick(t, tt, "Episode Two")
	waitFor(t, playing("ep-2"))
	playbackExpect(t, a.player.Speed() == 2, "next episode plays at %v×", a.player.Speed())
}

func TestPodcastEpisodeSyncsResumeProgressWithTheAccount(t *testing.T) {
	tone := playbackTone(t, 120)
	for _, tc := range []struct {
		name     string
		signedIn bool
		local    time.Duration
		want     time.Duration
	}{
		{"account progress", true, 0, 45 * time.Second},
		{"local position wins", true, 70 * time.Second, 70 * time.Second},
		{"signed out ignores account hint", false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, res := playbackApp(t)
			res.url = func(string, int) (string, error) { return tone, nil }
			var tracking []*http.Request
			if tc.signedIn {
				a.account.session.Set(playbackSignedIn(playbackRoundTrip(func(request *http.Request) (*http.Response, error) {
					get := request.Method == http.MethodGet
					if get {
						tracking = append(tracking, request)
					}
					body := ""
					if !get {
						body = `{"playbackTracking":{"videostatsPlaybackUrl":{"baseUrl":"https://s.youtube.com/api/stats/playback?docid=ep"},"videostatsWatchtimeUrl":{"baseUrl":"https://s.youtube.com/api/stats/watchtime?docid=ep"}}}`
					}
					return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
				})))
			}
			item := youtube.MusicItem{VideoID: "episode", Title: "Episode", Kind: youtube.KindEpisode, ProgressPercent: 25}
			a.episodes = nil
			if tc.local > 0 {
				a.episodes = []playstate.Episode{{VideoID: item.VideoID, Position: tc.local}}
			}
			a.play(item, []youtube.MusicItem{item})
			waitFor(t, a.player.Playing)
			playbackExpect(t, a.player.Position() >= tc.want, "episode started at %s, want >= %s", a.player.Position(), tc.want)
			if tc.signedIn {
				playbackExpect(t, len(tracking) == 1 && tracking[0].URL.Path == "/api/stats/playback", "start pings = %v", tracking)
				a.pause()
				playbackExpect(t, len(tracking) == 2 && tracking[1].URL.Path == "/api/stats/watchtime" && tracking[1].URL.Query().Get("final") == "1", "pause pings = %v", tracking)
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
	a, res := playbackApp(t)
	res.url = func(videoID string, n int) (string, error) {
		if n%2 == 0 {
			return "", errors.New("Temporary failure in name resolution")
		}
		return expired.URL + "/" + videoID + ".m4a", nil
	}
	q := tracks("a")
	a.play(q[0], q)
	waitFor(t, func() bool { a.update(a.poll); return a.playErr.Peek() != "" && !a.stream.busy() })
	playbackExpect(t, res.count("a") == 1+maxRecoveries && a.playErr.Peek() != "" && a.current.Peek().VideoID == "a", "resolved=%d playErr=%q current=%q", res.count("a"), a.playErr.Peek(), a.current.Peek().VideoID)
}

func TestAStreamThatBreaksOffAtTheEndPlaysTheNextTrack(t *testing.T) {
	data, err := os.ReadFile(playbackTone(t, 3))
	playbackExpect(t, err == nil, "read tone: %v", err)
	broken := filepath.Join(t.TempDir(), "broken.wav")
	playbackExpect(t, os.WriteFile(broken, data[:len(data)-4000], 0o644) == nil, "write broken tone")
	a, res := playbackApp(t)
	res.file = broken
	q := tracks("a", "b")
	a.play(q[0], q)
	waitFor(t, func() bool { return a.player.Failure() != "" })
	waitFor(t, func() bool { return a.total.Peek()-a.player.Position() <= endOfTrackLead })
	a.update(a.poll)
	playbackExpect(t, res.count("a") == 1 && a.current.Peek().VideoID == "b" && a.queue.index() == 1 && a.playErr.Peek() == "", "resolved=%d current=%q index=%d playErr=%q", res.count("a"), a.current.Peek().VideoID, a.queue.index(), a.playErr.Peek())
}

func waitFor(t testing.TB, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func tonesApp(t testing.TB, seconds int) (*app, *resolved) {
	t.Helper()
	tone := playbackTone(t, seconds)
	a, r := playbackApp(t)
	r.file = tone
	return a, r
}

func pollUntil(t testing.TB, a *app, what string, cond func() bool) {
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

func followsWithoutPause(t testing.TB, a *app, want string) {
	t.Helper()
	pollUntil(t, a, "track "+want, func() bool {
		if a.current.Peek().VideoID != want && a.player.Ended() && !a.stream.busy() {
			t.Fatalf("the stream ended before %s took over", want)
		}
		return a.current.Peek().VideoID == want
	})
}

func TestTheNextTrackIsReadiedAndFollowsWithoutAPause(t *testing.T) {
	a, res := tonesApp(t, 1)
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	pollUntil(t, a, "the next track to be readied", func() bool { return a.player.Preloaded() == "b" })
	playbackExpect(t, a.current.Peek().VideoID == "a", "b was readied after a ended")
	followsWithoutPause(t, a, "b")
	playbackExpect(t, a.queue.index() == 1 && a.playErr.Peek() == "" && !a.stream.busy() && res.count("b") == 1, "index=%d playErr=%q busy=%v b-resolves=%d", a.queue.index(), a.playErr.Peek(), a.stream.busy(), res.count("b"))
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
	playbackExpect(t, a.player.Preloaded() == "", "preloaded %q after the last track", a.player.Preloaded())
	pollUntil(t, a, "the queue to stop", func() bool { return !a.player.Active() })
	playbackExpect(t, a.current.Peek().VideoID == "a" && a.playErr.Peek() == "", "current=%q playErr=%q", a.current.Peek().VideoID, a.playErr.Peek())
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
	playbackExpect(t, a.current.Peek().VideoID == "a" && a.queue.index() == 0 && !a.player.Ended(), "repeat: current=%q index=%d ended=%v", a.current.Peek().VideoID, a.queue.index(), a.player.Ended())
}

func TestEditingTheQueueChangesWhatIsReadied(t *testing.T) {
	a, _ := tonesApp(t, 1)
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	pollUntil(t, a, "b to be readied", func() bool { return a.player.Preloaded() == "b" })
	a.removeFromQueue(1)
	playbackExpect(t, a.player.Preloaded() != "b", "still holding b after it left the queue")
	followsWithoutPause(t, a, "c")
	playbackExpect(t, a.queue.index() == 1, "index %d, want 1", a.queue.index())
}

func TestATrackThatCannotBeResolvedIsLeftToTheSkip(t *testing.T) {
	a, res := tonesApp(t, 1)
	res.err["b"] = errors.New("Video unavailable")
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	pollUntil(t, a, "the failed attempt", func() bool { return a.preloadFailed == "b" })
	playbackExpect(t, a.player.Preloaded() == "", "something is preloaded for a track that did not resolve")
	n := res.count("b")
	a.update(a.poll)
	a.update(a.poll)
	playbackExpect(t, res.count("b") == n, "a failed preload was retried on every poll")
	pollUntil(t, a, "c to play", func() bool { return a.current.Peek().VideoID == "c" && a.player.Playing() })
	playbackExpect(t, strings.Contains(a.notice, "Skipped Track b"), "notice = %q, want b skipped", a.notice)
}

func TestSkippingWhileATrackIsReadiedPlaysTheTrackChosen(t *testing.T) {
	a, _ := tonesApp(t, 3)
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	pollUntil(t, a, "b to be readied", func() bool { return a.player.Preloaded() == "b" })
	a.playVideoID("c")
	pollUntil(t, a, "c to play", func() bool { return a.current.Peek().VideoID == "c" && a.player.Playing() })
	_, advanced := a.player.Advanced()
	playbackExpect(t, a.queue.index() == 2 && !advanced, "index=%d advanced=%v", a.queue.index(), advanced)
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

func TestEditingTheQueueFromItsPanel(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c", "d")
	a.play(q[0], q)
	tt := playbackQueuePanel(t, a)
	tt.RightClickAt(playbackCenter(playbackFind(t, tt, "Track b")))
	tt.Frame()
	labels := []string{"Play next", "Move up", "Move down", "Remove from queue", "Start radio", "Add to playlist", "Copy"}
	height := playbackFind(t, tt, labels[0]).H
	for _, label := range labels {
		playbackExpect(t, playbackFind(t, tt, label).H == height, "menu entry %q has a different height", label)
	}
	playbackClick(t, tt, "Remove from queue")
	tt.Frame()
	playbackExpect(t, slices.Equal(ids(a.queue.items()), []string{"a", "c", "d"}), "after remove: %v", ids(a.queue.items()))
	from, to := playbackCenter(playbackFind(t, tt, "Track d")), playbackFind(t, tt, "Track c")
	tt.Press(from, 0)
	for y := from.Y; y > to.Y; y -= 4 {
		tt.MoveTo(ui.Point{X: from.X, Y: y})
	}
	tt.MoveTo(ui.Point{X: from.X, Y: to.Y + 2})
	tt.Release(ui.Point{X: from.X, Y: to.Y + 2})
	playbackExpect(t, slices.Equal(ids(a.queue.items()), []string{"a", "d", "c"}), "after drag: %v", ids(a.queue.items()))
	tt.RightClickAt(playbackCenter(playbackFind(t, tt, "Track a")))
	tt.Frame()
	playbackExpect(t, !tt.HasText("Remove from queue"), "the track playing offers a remove: %q", tt.Texts())
	a.menu.close()
	a.sync()
	tt.Frame()
	playbackClick(t, tt, "Clear queue")
	playbackExpect(t, slices.Equal(ids(a.queue.items()), []string{"a"}) && a.current.Peek().VideoID == "a", "after clear: %v, playing %q", ids(a.queue.items()), a.current.Peek().VideoID)
}

func TestPlayingAQueuedTrackNext(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		names := []string{"p0", "p1", "p2", "p3", "p4", "p5"}
		n := rapid.IntRange(2, len(names)).Draw(t, "tracks")
		q := tracks(names[:n]...)
		target := rapid.IntRange(1, n-1).Draw(t, "target")
		a, _ := playbackApp(r)
		a.play(q[0], q)
		tt := playbackQueuePanel(r, a)
		tt.RightClickAt(playbackCenter(playbackFind(t, tt, q[target].Title)))
		tt.Frame()
		playbackClick(t, tt, "Play next")
		tt.Frame()
		want := slices.Insert(ids(q), 1, q[target].VideoID)
		playbackExpect(t, slices.Equal(ids(a.queue.items()), want) && !a.menu.open.Peek() && a.current.Peek().VideoID == q[0].VideoID && a.queue.index() == 0, "after Play next: queue=%v want=%v menu=%v current=%q index=%d", ids(a.queue.items()), want, a.menu.open.Peek(), a.current.Peek().VideoID, a.queue.index())
		tt.RightClickAt(playbackCenter(playbackFind(t, tt, q[target].Title)))
		tt.Frame()
		playbackExpect(t, tt.HasText("Play next"), "the song that plays next offers no Play next: %q", tt.Texts())
		a.menu.close()
		a.sync()
		tt.Frame()
		playbackExpect(t, slices.Equal(ids(a.queue.items()), want), "opening the menu changed the queue: %v", ids(a.queue.items()))
	})
}

func TestAQueueRowShowsItsActionsUnderThePointer(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c")
	for i, duration := range []string{"3:42", "2:18", "4:05"} {
		q[i].Duration = duration
	}
	a.downloads.lib.Add(offline.Song{Item: youtube.MusicItem{VideoID: "b", Title: "Track b"}})
	a.play(q[0], q)
	tt := playbackQueuePanel(t, a)
	tt.Frame()
	row := playbackFind(t, tt, "Track b")
	tt.MoveTo(playbackCenter(row))
	tt.Frame()
	playbackExpect(t, !tt.HasText("Downloaded"), "a queue row carries the download mark: %q", tt.Texts())
	length, cross := playbackFind(t, tt, "2:18"), playbackFind(t, tt, "Remove Track b from queue")
	menu := playbackFind(t, tt, "More options for Track b")
	playbackExpect(t, cross.X < length.X && cross.X+cross.W <= length.X && length.X-(cross.X+cross.W) <= 24 && menu.X < length.X, "cross %.0f..%.0f, length %.0f, menu %.0f", cross.X, cross.X+cross.W, length.X, menu.X)
	gap := row.X + row.W - (length.X + length.W)
	playbackExpect(t, gap >= 0 && gap <= 12, "length ends %.0f DIPs from the row edge", gap)
	playbackExpect(t, menu.X+menu.W >= length.X+length.W, "menu ends at %.0f before the length edge %.0f", menu.X+menu.W, length.X+length.W)
	playbackClick(t, tt, "More options for Track b")
	tt.Frame()
	playbackExpect(t, a.menu.open.Peek() && tt.HasText("Remove from queue"), "menu open=%v texts=%q", a.menu.open.Peek(), tt.Texts())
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
	tt.MoveTo(playbackCenter(playbackFind(t, tt, "Linked Track")))
	tt.Frame()
	playbackExpect(t, tt.HasText("Add Linked Track to queue") && tt.HasText("Play Linked Track next"), "row hover buttons missing: %q", tt.Texts())
	playbackClick(t, tt, "Play Linked Track next")
	tt.Frame()
	playbackExpect(t, slices.Equal(ids(a.queue.items()), []string{"a", "linked-track", "b"}) && a.current.Peek().VideoID == "a" && a.queue.index() == 0, "queue=%v current=%q index=%d", ids(a.queue.items()), a.current.Peek().VideoID, a.queue.index())
}

func TestAMenuButtonShowsOnHoverInEveryList(t *testing.T) {
	a := newTestApp(t)
	a.router.Push("/playlist/VLPL_metadata")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	tt.MoveTo(playbackCenter(playbackFind(t, tt, "Linked Track")))
	tt.Frame()
	playbackClick(t, tt, "More options for Linked Track")
	tt.Frame()
	playbackExpect(t, a.menu.open.Peek(), "the music list's menu button did not open the menu")
	a.menu.close()
	a.sync()
	tt.Frame()
	b, _ := playbackApp(t)
	q := tracks("a", "b", "c")
	b.play(q[0], q)
	qt := playbackQueuePanel(t, b)
	qt.Frame()
	qt.MoveTo(playbackCenter(playbackFind(t, qt, "Track b")))
	qt.Frame()
	playbackClick(t, qt, "More options for Track b")
	qt.Frame()
	playbackExpect(t, b.menu.open.Peek(), "the queue's menu button did not open the menu")
	b.menu.close()
	b.sync()
}

func TestADownloadedSongKeepsItsMarkOnAPage(t *testing.T) {
	a := newTestApp(t)
	a.downloads.lib.Add(offline.Song{Item: youtube.MusicItem{VideoID: "linked-track", Title: "Linked Track"}})
	a.router.Push("/playlist/VLPL_metadata")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	playbackExpect(t, tt.HasText("Downloaded"), "the playlist row lost its download mark: %q", tt.Texts())
}

func TestQueueSelectionCursorUsesRenderedRowWithRecommendations(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	a.queue.appendGenerated(tracks("recommended"))
	tt := playbackQueuePanel(t, a)
	playbackExpect(t, clickWith(tt, ui.Cmd, "Track recommended") == nil, "cmd-click Track recommended")
	row := a.queue.rowOf(3)
	playbackExpect(t, a.nowPlaying.queueSelectionCursor == row && a.current.Peek().VideoID == "a", "cursor %d current %q, want row %d and a", a.nowPlaying.queueSelectionCursor, a.current.Peek().VideoID, row)
	playbackExpect(t, clickWith(tt, ui.Shift, "Track b") == nil, "shift-click Track b")
	playbackExpect(t, a.nowPlaying.queueSelection.Len() == 3 && a.nowPlaying.queueSelectionCursor == a.queue.rowOf(1), "selection=%d cursor=%d", a.nowPlaying.queueSelection.Len(), a.nowPlaying.queueSelectionCursor)
}

func TestQueueSelectionMovesAndRemovesTogether(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c", "d")
	a.play(q[0], q)
	tt := playbackQueuePanel(t, a)
	tt.Frame()
	playbackExpect(t, clickWith(tt, ui.Cmd, "Track b") == nil, "cmd-click Track b")
	playbackExpect(t, clickWith(tt, ui.Cmd, "Track c") == nil, "cmd-click Track c")
	tt.Frame()
	playbackExpect(t, a.current.Peek().VideoID == "a" && a.nowPlaying.queueSelection.Len() == 2, "selected %d tracks and started %q", a.nowPlaying.queueSelection.Len(), a.current.Peek().VideoID)
	from, to := playbackCenter(playbackFind(t, tt, "Track b")), playbackFind(t, tt, "Track d")
	endY := to.Y + to.H - 1
	tt.Press(from, 0)
	for y := from.Y; y < endY; y += 4 {
		tt.MoveTo(ui.Point{X: from.X, Y: y})
	}
	tt.MoveTo(ui.Point{X: from.X, Y: endY})
	tt.Release(ui.Point{X: from.X, Y: endY})
	playbackExpect(t, slices.Equal(ids(a.queue.items()), []string{"a", "d", "b", "c"}) && a.nowPlaying.queueSelection.Len() == 0, "dragging selected row left queue %v selection %d", ids(a.queue.items()), a.nowPlaying.queueSelection.Len())
	playbackExpect(t, clickWith(tt, ui.Cmd, "Track b") == nil, "cmd-click Track b")
	playbackExpect(t, clickWith(tt, ui.Cmd, "Track c") == nil, "cmd-click Track c")
	tt.RightClickAt(playbackCenter(playbackFind(t, tt, "Track d")))
	tt.Frame()
	playbackExpect(t, a.nowPlaying.queueSelection.Len() == 2 && tt.HasText("Remove 2 tracks"), "context menu dropped selection: %d, %q", a.nowPlaying.queueSelection.Len(), tt.Texts())
	playbackClick(t, tt, "Remove 2 tracks")
	playbackExpect(t, slices.Equal(ids(a.queue.items()), []string{"a", "d"}) && a.current.Peek().VideoID == "a", "batch remove left queue %v current %q", ids(a.queue.items()), a.current.Peek().VideoID)
}

func TestPlayerMetadataLinksNavigateWithoutInterruptingPlayback(t *testing.T) {
	tone := playbackTone(t, 600)
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		full, guest := rapid.Bool().Draw(t, "full"), rapid.Bool().Draw(t, "guest")
		label := "Go to artist: Aurora Vale"
		if guest {
			label = "Go to artist: Guest Artist"
		}
		path := "/artist/UCartist"
		if guest {
			path = "/artist/UCguest"
		}
		a, res := playbackApp(r)
		res.url = func(string, int) (string, error) { return tone, nil }
		a.router.Push("/playlist/VLPL_metadata")
		tt := newTester(r, a.view, 1440, 900)
		playbackClick(t, tt, "Linked Track")
		pollUntil(r, a, "playing", func() bool { return a.player.Playing() && a.player.Position() > 0 })
		tt.Frame()
		if full {
			playbackClick(t, tt, "Open the player")
			tt.Advance(time.Second)
		}
		position, resolves, seek := a.player.Position(), res.count("linked-track"), a.seekVersion
		queue, index := ids(a.queue.items()), a.queue.index()
		if full {
			tabTo(r.T, tt, label)
			tt.Key(0, ui.KeyEnter)
			playbackExpect(t, a.nowPlaying.closing.Peek(), "metadata navigation skipped the close animation")
		} else {
			playbackClick(t, tt, label)
		}
		tt.Advance(time.Second)
		playbackExpect(t, a.router.Path() == path && !a.nowPlaying.open.Peek() && tt.HasText("Artist Track"), "metadata page: path=%s open=%v texts=%q", a.router.Path(), a.nowPlaying.open.Peek(), tt.Texts())
		playbackExpect(t, a.player.Playing() && a.player.Position() >= position && a.current.Peek().VideoID == "linked-track" && a.queue.index() == index && slices.Equal(queue, ids(a.queue.items())) && a.seekVersion == seek && res.count("linked-track") == resolves, "metadata navigation changed playback")
		playbackClick(t, tt, "Back")
		tt.Advance(time.Second)
		playbackExpect(t, a.router.Path() == "/playlist/VLPL_metadata" && tt.HasText("Unlinked Track"), "Back path=%s texts=%q", a.router.Path(), tt.Texts())
	})
}

func TestAlbumTrackLinksToTheAlbumArtist(t *testing.T) {
	tone := playbackTone(t, 30)
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		full := rapid.Bool().Draw(t, "full")
		a, res := playbackApp(r)
		res.url = func(string, int) (string, error) { return tone, nil }
		a.router.Push("/album/MPREb_nested")
		tt := newTester(r, a.view, 1440, 900)
		playbackClick(t, tt, "Album Track One")
		pollUntil(r, a, "playing", a.player.Playing)
		tt.Frame()
		if full {
			playbackClick(t, tt, "Open the player")
			tt.Advance(time.Second)
		}
		playbackExpect(t, hasLink(tt, "Go to artist: Aurora Vale") && hasLink(tt, "Go to album: After Hours"), "album track has no credits in the player: %q", tt.Texts())
		mini := newTester(r, a.miniPlayer, miniWidth, miniHeight)
		mini.Frame()
		playbackExpect(t, mini.HasText("Aurora Vale • After Hours") && a.trayTip() == "Album Track One — Aurora Vale • After Hours", "mini player %q, tray %q", mini.Texts(), a.trayTip())
		if full {
			tabTo(r.T, tt, "Go to artist: Aurora Vale")
			tt.Key(0, ui.KeyEnter)
		} else {
			playbackClick(t, tt, "Go to artist: Aurora Vale")
		}
		tt.Advance(time.Second)
		playbackExpect(t, a.router.Path() == "/artist/UCartist" && a.player.Playing() && a.current.Peek().VideoID == "nested-track", "artist link opened %q, playing %v", a.router.Path(), a.player.Playing())
	})
}

func TestPlayerMetadataLinksStayInMainAppAndDisappearWithTheTrack(t *testing.T) {
	a, _ := tonesApp(t, 30)
	a.router.Push("/playlist/VLPL_metadata")
	tt := newTester(t, a.view, 1000, 700)
	playbackClick(t, tt, "Linked Track")
	pollUntil(t, a, "playing", a.player.Playing)
	playbackClick(t, tt, "Open the player")
	tt.Advance(time.Second)
	playbackExpect(t, hasLink(tt, "Go to album: Deep Focus") && hasLink(tt, "Go to artist: Aurora Vale"), "main player has no metadata links")
	a.notch.cutout.Set(mygo.Rectangle{Width: 180, Height: 32})
	a.settings.ShowNotch = true
	notch := newTester(t, a.notchView, 284, 38)
	playbackClick(t, notch, "Open notch lyrics")
	notch.Resize(480, 190)
	notch.Advance(time.Second)
	mini := newTester(t, a.miniPlayer, miniWidth, miniHeight)
	for _, panel := range []*ui.Tester{mini, notch} {
		playbackExpect(t, !hasLink(panel, "Go to album: Deep Focus") && !hasLink(panel, "Go to artist: Aurora Vale"), "metadata links leaked into a secondary player")
	}
	playbackClick(t, tt, "Next")
	tt.Advance(time.Second)
	playbackExpect(t, a.current.Peek().VideoID == "unlinked-track" && !hasLink(tt, "Go to album: Deep Focus") && !hasLink(tt, "Go to artist: Aurora Vale") && tt.HasText("Unknown artist • Unknown album"), "unlinked track inherited destinations or lost metadata")
	a.player.Pause()
	a.seek(0)
	pollUntil(t, a, "the seek to the start", func() bool { return !a.seeking.busy() })
	playbackClick(t, tt, "Previous")
	tt.Advance(time.Second)
	playbackExpect(t, hasLink(tt, "Go to artist: Aurora Vale"), "links did not return with the track")
	a.playErr.Set("This track is unavailable.")
	a.sync()
	tt.Frame()
	playbackExpect(t, tt.HasText(a.playErr.Peek()) && !hasLink(tt, "Go to artist: Aurora Vale"), "metadata links hid the playback error")
}

func TestNarrowPlayerBarRevealsVerticalVolumeSliderOnHover(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		w := float32(rapid.IntRange(820, 1180).Draw(t, "width"))
		h := float32(rapid.IntRange(600, 1000).Draw(t, "height"))
		a, _ := playbackApp(r)
		a.current.Set(tracks("a")[0])
		tt := newTester(r, a.view, w, h)
		tt.Frame()
		mute := playbackFind(t, tt, "Mute")
		_, shown := tt.Find("Volume")
		playbackExpect(t, !shown, "volume slider visible before hover at %.0fx%.0f", w, h)
		tt.MoveTo(playbackCenter(mute))
		volume := playbackFind(t, tt, "Volume")
		playbackExpect(t, volume.H > volume.W, "narrow volume slider is not vertical: %+v", volume)
		tt.MoveTo(playbackCenter(volume))
		_, shown = tt.Find("Volume")
		playbackExpect(t, shown, "moving onto the slider closes its hover panel")
		tt.ClickAt(ui.Point{X: volume.X + volume.W/2, Y: volume.Y + 8})
		playbackExpect(t, a.volume >= 95, "clicking the vertical slider up left volume %v", a.volume)
		tt.MoveTo(ui.Point{X: 24, Y: 24})
		tt.Advance(200 * time.Millisecond)
		_, shown = tt.Find("Volume")
		playbackExpect(t, !shown, "moving away leaves the slider open")
	})
}

func TestTheWindowTitleNamesTheTrackPlaying(t *testing.T) {
	a, _ := tonesApp(t, 3)
	item := youtube.MusicItem{VideoID: "a", Title: "All Because of You", Artist: "Bill", Artists: "Bill Withers, Grover Washington"}
	playbackExpect(t, a.windowTitle() == "Meiro", "before playing the title is %q", a.windowTitle())
	a.play(item, []youtube.MusicItem{item})
	pollUntil(t, a, "a to play", func() bool { return a.player.Playing() })
	playbackExpect(t, a.windowTitle() == "Bill Withers, Grover Washington - All Because of You", "while playing the title is %q", a.windowTitle())
	radio := youtube.MusicItem{VideoID: "b", Title: "Kitto Coaster", Subtitle: "Ado", Kind: youtube.KindTrack}
	a.play(radio, []youtube.MusicItem{radio})
	pollUntil(t, a, "b to play", func() bool { return a.current.Peek().VideoID == "b" && a.player.Playing() })
	playbackExpect(t, a.windowTitle() == "Ado - Kitto Coaster", "a row without artist leaves the title %q", a.windowTitle())
	a.togglePlay()
	playbackExpect(t, a.windowTitle() == "Meiro", "once paused the title is %q", a.windowTitle())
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
	playbackClick(t, tt, "Linked Track")
	pollUntil(t, a, "the track to play", a.player.Playing)
	playbackExpect(t, len(media.states) > 0, "nothing was published to the media controls")
	last := media.states[len(media.states)-1]
	playbackExpect(t, last.Artist == "Aurora Vale, Guest Artist" && last.Album == "Deep Focus", "media controls name %q / %q", last.Artist, last.Album)
	a.historyWriter.Wait()
	saved := history.Read(a.historyPath)
	playbackExpect(t, len(saved) == 1 && saved[0].Artist == "Aurora Vale, Guest Artist", "saved history = %+v", saved)
}

func TestClickingThePlayingQueueRowTogglesPlayback(t *testing.T) {
	a, _ := tonesApp(t, 600)
	items := tracks("a", "b")
	a.play(items[0], items)
	pollUntil(t, a, "a to play", func() bool { return a.player.Playing() })
	tt := newTester(t, a.view, 1180, 850)
	tt.Frame()
	playbackClick(t, tt, "Track a")
	tt.Frame()
	next := playbackFind(t, tt, "Track b")
	rowA := func() { tt.ClickAt(ui.Point{X: next.X + next.W/2, Y: next.Y + next.H/2 - rowHeight}) }
	rowA()
	playbackExpect(t, a.player.Paused(), "clicking the playing row did not pause")
	rowA()
	playbackExpect(t, a.player.Playing() && a.current.Peek().VideoID == "a", "clicking again: playing=%v current=%q", a.player.Playing(), a.current.Peek().VideoID)
	playbackClick(t, tt, "Track b")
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
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"image/png"}}, Body: io.NopCloser(&body), Request: request}, nil
}

func TestThePlayerCoverCrossfadesBetweenTracks(t *testing.T) {
	a := newTestApp(t)
	a.thumbs.Close()
	var art artFlag
	a.thumbs = artwork.New(&http.Client{Transport: twoCovers{}}, art.loaded)
	t.Cleanup(a.thumbs.Close)
	red, blue := "https://img.test/red", "https://img.test/blue"
	a.queue.restore(playstate.State{Items: []youtube.MusicItem{{VideoID: "fade-a", Title: "Fade A", Thumbnail: red, Kind: youtube.KindTrack}, {VideoID: "fade-b", Title: "Fade B", Thumbnail: blue, Kind: youtube.KindTrack}}, Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	a.router.Push("/home")
	tt := newTester(t, a.view, 1000, 700)
	info, ok := tt.AccessNamed("Open the player")
	playbackExpect(t, ok, "no player bar: %q", tt.Texts())
	pixel := func() color.RGBA { return tt.Image().RGBAAt(int(info.Bounds.X+30), int(info.Bounds.Y+info.Bounds.H/2)) }
	waitPixel := func(what string, ok func(color.RGBA) bool) {
		deadline := time.Now().Add(3 * time.Second)
		for !ok(pixel()) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: pixel is %v", what, pixel())
			}
			art.pump(a)
			tt.Frame()
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitPixel("first cover is not red", func(c color.RGBA) bool { return c.R >= 200 && c.B <= 20 })
	a.thumbs.Bitmap(blue, 160)
	deadline := time.Now().Add(3 * time.Second)
	for a.thumbs.Bitmap(blue, 160) == nil {
		if time.Now().After(deadline) {
			t.Fatal("the next cover did not load")
		}
		art.pump(a)
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	playbackClick(t, tt, "Next")
	faded := false
	for range 20 {
		tt.Advance(25 * time.Millisecond)
		tt.Frame()
		if c := pixel(); c.R > 20 && c.B > 20 {
			faded = true
		}
	}
	playbackExpect(t, faded, "the cover cut to the next track instead of fading")
	tt.Advance(time.Second)
	waitPixel("the next cover is not blue", func(c color.RGBA) bool { return c.R <= 20 && c.B >= 200 })
}

func TestRemovingAQueuedTrackGlidesTheRowsBelowIntoPlace(t *testing.T) {
	a, _ := playbackApp(t)
	q := tracks("a", "b", "c", "d")
	a.play(q[0], q)
	tt := playbackQueuePanel(t, a)
	top := func() float32 { return playbackFind(t, tt, "Track d").Y }
	start := top()
	a.removeFromQueue(1)
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	tt.Frame()
	mid := top()
	tt.Advance(time.Second)
	tt.Frame()
	end := top()
	playbackExpect(t, end < mid && mid < start, "Track d was at %v, %v after removal and %v settled", start, mid, end)
}

func TestNowPlayingStacksThePanelBelowInATallWindow(t *testing.T) {
	playbackCheck(t, func(t *rapid.T, r *playbackRapidTB) {
		w := rapid.IntRange(700, 1200).Draw(t, "width")
		h := rapid.IntRange(max(900, int(float64(w)*1.2)+1), 2000).Draw(t, "height")
		tt := playbackOpenPlayer(r, float32(w), float32(h))
		volume, upNext, related := playbackFind(t, tt, "Volume"), playbackFind(t, tt, "Up next"), playbackFind(t, tt, "Related")
		playbackExpect(t, upNext.Y >= volume.Y+volume.H, "%dx%d: panel tabs at %.0f not below controls ending %.0f", w, h, upNext.Y, volume.Y+volume.H)
		playbackExpect(t, upNext.Y <= float32(h)*0.75, "%dx%d: panel starts at %.0f", w, h, upNext.Y)
		playbackExpect(t, related.X+related.W-upNext.X >= float32(w)-220, "%dx%d: panel tabs span %.0f", w, h, related.X+related.W-upNext.X)
	})
}

func TestNowPlayingGrowsWithALargeWindow(t *testing.T) {
	measure := func(w, h int) (controls, play, side, panel float32) {
		tt := playbackOpenPlayer(t, float32(w), float32(h))
		position, button, shuffle := playbackFind(t, tt, "Position"), playbackFind(t, tt, "Play"), playbackFind(t, tt, "Shuffle")
		upNext, _ := tt.Find("Up next")
		related, _ := tt.Find("Related")
		return position.W, button.H, shuffle.H, related.X + related.W - upNext.X
	}
	controls, play, side, _ := measure(1000, 800)
	playbackExpect(t, controls == 280 && play == 72 && side == 48, "medium window controls=%v play=%v side=%v", controls, play, side)
	controls, play, side, panel := measure(1920, 1045)
	playbackExpect(t, controls >= 480 && play == 72 && side == 56 && panel >= 560, "full HD controls=%v play=%v side=%v panel=%v", controls, play, side, panel)
}

func TestNowPlayingArtworkStaysBesideTheNavigationRail(t *testing.T) {
	tt := playbackOpenPlayer(t, 1200, 1040)
	closePlayer, title := playbackFind(t, tt, "Close the player"), playbackFind(t, tt, "Track a")
	playbackExpect(t, title.X >= closePlayer.X, "artwork title starts at %.0f, left of player edge %.0f", title.X, closePlayer.X)
}
