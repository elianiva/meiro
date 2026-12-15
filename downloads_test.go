package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/youtube"
)

func downloadTone(t *testing.T) string {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	tone := filepath.Join(t.TempDir(), "tone.wav")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=duration=5", tone).CombinedOutput(); err != nil {
		t.Fatalf("making a tone: %v: %s", err, out)
	}
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeFile(w, r, tone)
	}))
	t.Cleanup(media.Close)
	return media.URL + "/audio"
}

type downloadUnreachable struct{}

func (downloadUnreachable) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("dial tcp: no route to host")
}

func audioFiles(t testing.TB, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if entry.Name() != "downloads.json" {
			names = append(names, entry.Name())
		}
	}
	return names
}

func TestDownloadsKeepTheAppRunningUnderGeneratedSizes(t *testing.T) {
	mediaURL := downloadTone(t)
	rapid.Check(t, func(rt *rapid.T) {
		bt := likeRapidTB{t, rt}
		n := rapid.IntRange(1, 4).Draw(rt, "songs")
		a := likeApp(bt, false)
		a.openDownloads(filepath.Join(bt.TempDir(), "Downloads"))
		r := &resolved{err: map[string]error{}, url: func(string, int) (string, error) { return mediaURL, nil }}
		a.streams = audio.NewURLs(r.resolve)
		held, released, reason := 0, 0, ""
		a.keepRunning = func(why string) func() {
			held++
			reason = why
			return func() { released++ }
		}
		items := make([]youtube.MusicItem, n)
		for i := range items {
			items[i] = youtube.MusicItem{VideoID: fmt.Sprintf("dl-%d", i), Title: fmt.Sprintf("Download %d", i), Kind: youtube.KindTrack}
		}
		a.queueDownloads(items, true)
		likeCheck(rt, held == 1 && released == 1 && reason == "Downloading songs", "two downloads held %d, released %d, for %q", held, released, reason)
		likeCheck(rt, len(a.downloads.lib.Songs) == n && a.downloads.release == nil, "%d songs saved and release held=%v after %d downloads", len(a.downloads.lib.Songs), a.downloads.release != nil, n)
		for _, item := range items {
			likeCheck(rt, !a.downloading(item.VideoID), "still downloading %q", item.VideoID)
		}
		a.downloads.writer.Wait()
	})
}

func TestADownloadedAlbumPlaysOffline(t *testing.T) {
	mediaURL := downloadTone(t)
	resetFakes()
	t.Cleanup(resetFakes)
	dir := filepath.Join(t.TempDir(), "Downloads")
	a := likeApp(t, false)
	a.openDownloads(dir)
	r := &resolved{err: map[string]error{}, url: func(string, int) (string, error) { return mediaURL, nil }}
	a.streams = audio.NewURLs(r.resolve)
	tt := newTester(t, a.view, 1000, 700)
	b := likeApp(t, false)
	b.openDownloads(dir)
	offline := &resolved{err: map[string]error{}, url: func(string, int) (string, error) { return "", errors.New("offline") }}
	b.streams = audio.NewURLs(offline.resolve)
	b.account.public = youtube.NewClient(youtube.Options{APIKey: "test", HTTPClient: &http.Client{Transport: downloadUnreachable{}}})
	tb := newTester(t, b.view, 1000, 700)
	rapid.Check(t, func(rt *rapid.T) {
		width := rapid.IntRange(900, 1200).Draw(rt, "width")
		resetFakes()
		a.menu.close()
		a.openDownloads(dir)
		a.router.Push("/album/MPREb_test")
		a.pages.Clear()
		a.reloadPage()
		tt.Resize(float32(width), 700)
		tt.Advance(5 * time.Second)
		likeCheck(rt, tt.Click("Download") == nil, "no Download: %q", tt.Texts())
		tt.Frame()
		a.downloads.writer.Wait()
		likeCheck(rt, tt.HasText("Downloaded") && len(audioFiles(t, dir)) == 1, "the album did not download: files=%q texts=%q", audioFiles(t, dir), tt.Texts())
		likeCheck(rt, tt.Click("Downloads") == nil, "no Downloads: %q", tt.Texts())
		tt.Frame()
		a.router.Back()
		tt.Frame()
		likeCheck(rt, a.path() == "/album/MPREb_test" && !tt.HasText("Albums and playlists") && tt.HasText("Album Track One"), "the album page took the Downloads content: path=%q texts=%q", a.path(), tt.Texts())
		b.player.Stop()
		b.current.Set(youtube.MusicItem{})
		b.queue.replace(youtube.MusicItem{}, nil, 0, "")
		b.playErr.Set("")
		b.menu.close()
		b.openDownloads(dir)
		b.router.Push("/downloads")
		b.pages.Clear()
		b.reloadPage()
		b.touch(b.t.downloads)
		tb.Resize(float32(width), 700)
		tb.Advance(5 * time.Second)
		likeCheck(rt, tb.HasText("Deep Focus") && tb.HasText("Album Track One"), "the Downloads page should list the album and its song: %q", tb.Texts())
		likeCheck(rt, tb.Click("Deep Focus") == nil, "no album: %q", tb.Texts())
		tb.Frame()
		likeCheck(rt, b.path() == "/album/MPREb_test" && tb.HasText("Album Track One"), "the album should open from its download: path=%q texts=%q", b.path(), tb.Texts())
		likeCheck(rt, tb.Click("Album Track One") == nil, "no album song: %q", tb.Texts())
		tb.Frame()
		likeCheck(rt, b.current.Peek().VideoID == "vid-3" && b.playErr.Peek() == "" && !offline.asked("vid-3"), "the song should play from its download: current=%q err=%q resolved=%v", b.current.Peek().VideoID, b.playErr.Peek(), offline.asked("vid-3"))
		b.player.Stop()
		likeCheck(rt, tb.Click("Downloaded") == nil, "no Downloaded: %q", tb.Texts())
		tb.Frame()
		b.downloads.writer.Wait()
		likeCheck(rt, len(audioFiles(t, dir)) == 0 && tb.HasText("Download"), "removing the download left files=%q texts=%q", audioFiles(t, dir), tb.Texts())
	})
}

func TestADownloadedPlaylistPicksUpASongAddedLater(t *testing.T) {
	mediaURL := downloadTone(t)
	resetFakes()
	t.Cleanup(resetFakes)
	fakePlaylistGrows.Store(false)
	t.Cleanup(func() { fakePlaylistGrows.Store(false) })
	a := likeApp(t, false)
	tt := newTester(t, a.view, 1000, 700)
	rapid.Check(t, func(rt *rapid.T) {
		bt := likeRapidTB{t, rt}
		opens := rapid.IntRange(1, 3).Draw(rt, "opens")
		dir := filepath.Join(bt.TempDir(), "Downloads")
		resetFakes()
		fakePlaylistGrows.Store(false)
		a.openDownloads(dir)
		r := &resolved{err: map[string]error{}, url: func(string, int) (string, error) { return mediaURL, nil }}
		a.streams = audio.NewURLs(r.resolve)
		a.menu.close()
		a.router.Push("/playlist/VLPL_grows")
		a.pages.Clear()
		a.reloadPage()
		tt.Advance(5 * time.Second)
		likeCheck(rt, len(audioFiles(bt, dir)) == 0, "opening an undownloaded playlist saved %q", audioFiles(bt, dir))
		likeCheck(rt, tt.Click("Download") == nil, "no Download: %q", tt.Texts())
		tt.Frame()
		a.downloads.writer.Wait()
		likeCheck(rt, tt.HasText("Downloaded") && len(audioFiles(bt, dir)) == 1, "the playlist did not download: files=%q texts=%q", audioFiles(bt, dir), tt.Texts())
		fakePlaylistGrows.Store(true)
		for range opens {
			likeCheck(rt, tt.Click("Downloads") == nil, "no Downloads: %q", tt.Texts())
			tt.Frame()
			a.pages.Clear()
			likeCheck(rt, tt.Click("Growing Playlist") == nil, "no playlist: %q", tt.Texts())
			tt.Frame()
			a.downloads.writer.Wait()
		}
		likeCheck(rt, tt.HasText("Growing Track Two") && tt.HasText("Downloaded") && len(audioFiles(bt, dir)) == 2, "the new song was not downloaded: files=%q texts=%q", audioFiles(bt, dir), tt.Texts())
		collection, ok := a.downloads.lib.Collection("VLPL_grows")
		likeCheck(rt, ok && slices.Equal(collection.Tracks, []string{"grow-one", "grow-two"}), "collection=%#v, want both songs in the playlist's order", collection)
		likeCheck(rt, r.count("grow-one") == 1 && r.count("grow-two") == 1, "songs were fetched %d and %d times, want once each", r.count("grow-one"), r.count("grow-two"))
		page, ok := a.offlinePage("VLPL_grows")
		likeCheck(rt, ok, "the playlist has no offline page")
		var titles []string
		for _, item := range page.Items {
			titles = append(titles, item.Title)
		}
		likeCheck(rt, slices.Equal(titles, []string{"Growing Track One", "Growing Track Two"}), "the offline page holds %q, want both songs", titles)
	})
}
