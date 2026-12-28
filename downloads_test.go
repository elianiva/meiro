package main

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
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
	tone := playbackTone(t, 5)
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeFile(w, r, tone)
	}))
	t.Cleanup(media.Close)
	return media.URL + "/audio"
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
		must(rt, held == 1 && released == 1 && reason == "Downloading songs", "two downloads held %d, released %d, for %q", held, released, reason)
		must(rt, len(a.downloads.lib.Songs) == n && a.downloads.release == nil, "%d songs saved and release held=%v after %d downloads", len(a.downloads.lib.Songs), a.downloads.release != nil, n)
		for _, item := range items {
			must(rt, !a.downloading(item.VideoID), "still downloading %q", item.VideoID)
		}
		a.downloads.writer.Wait()
	})
}

// TestDownloadsFollowASimpleModel takes random steps through what a user does
// with downloads and compares the app with plain lists after every step.
func TestDownloadsFollowASimpleModel(t *testing.T) {
	mediaURL := downloadTone(t)
	type entry struct {
		id     string
		single bool
	}
	find := func(list []entry, id string) int {
		return slices.IndexFunc(list, func(e entry) bool { return e.id == id })
	}
	drop := func(list []entry, gone func(entry) bool) []entry {
		return slices.DeleteFunc(slices.Clone(list), gone)
	}
	songIDs, playlistIDs := []string{"a", "b", "c", "d", "e", "f", "g", "h"}, []string{"VLPL_x", "VLPL_y", "VLPL_z"}
	rapid.Check(t, func(rt *rapid.T) {
		bt := likeRapidTB{t, rt}
		a := likeApp(bt, false)
		a.openDownloads(filepath.Join(bt.TempDir(), "Downloads"))
		rt.Cleanup(a.downloads.writer.Wait)
		var work []func()
		a.run = func(fn func()) { work = append(work, fn) }
		held := 0
		a.keepRunning = func(string) func() { held++; return func() { held-- } }
		r := &resolved{err: map[string]error{}, url: func(string, int) (string, error) { return mediaURL, nil }}
		a.streams = audio.NewURLs(r.resolve)

		// The model: what waits, the active song first; what is saved, the
		// newest first; and the songs of each downloaded playlist.
		var pending, saved []entry
		lists := map[string][]string{}
		listed := func(id string) bool {
			for _, tracks := range lists {
				if slices.Contains(tracks, id) {
					return true
				}
			}
			return false
		}
		queue := func(id string, single bool) {
			if find(saved, id) >= 0 {
				return
			}
			if i := find(pending, id); i >= 0 {
				pending[i].single = pending[i].single || single
				return
			}
			pending = append(pending, entry{id, single})
		}

		songs, playlists := rapid.SampledFrom(songIDs), rapid.SampledFrom(playlistIDs)
		pages := rapid.SliceOfN(rapid.SampledFrom(append([]string{""}, songIDs...)), 1, 12)
		// page draws a playlist's songs, and their IDs without gaps and repeats.
		page := func() (items []youtube.MusicItem, ids []string) {
			for _, id := range pages.Draw(rt, "page") {
				items = append(items, youtube.MusicItem{VideoID: id, Title: id, Kind: youtube.KindTrack})
				if id != "" && !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
			return items, ids
		}
		steps := map[string]func(){
			"download a playlist": func() {
				id := playlists.Draw(rt, "playlist")
				items, ids := page()
				a.downloadCollection(youtube.MusicItem{BrowseID: id, Kind: youtube.KindPlaylist}, items)
				lists[id] = ids
				for _, song := range ids {
					queue(song, false)
				}
			},
			"open a playlist that changed": func() {
				id := playlists.Draw(rt, "playlist")
				items, ids := page()
				a.syncCollectionDownload(&pageData{feed: pageState{items: items}}, routeByID(routePlaylist), id)
				had, ok := lists[id]
				added := slices.DeleteFunc(slices.Clone(ids), func(song string) bool { return slices.Contains(had, song) })
				if !ok || len(added) == 0 {
					return
				}
				for _, song := range had {
					if !slices.Contains(ids, song) {
						ids = append(ids, song)
					}
				}
				lists[id] = ids
				for _, song := range added {
					queue(song, false)
				}
			},
			"download a song": func() {
				id := songs.Draw(rt, "song")
				a.downloadSong(youtube.MusicItem{VideoID: id, Title: id, Kind: youtube.KindTrack})
				if i := find(saved, id); i >= 0 && !saved[i].single {
					saved = append([]entry{{id, true}}, slices.Delete(saved, i, i+1)...)
				}
				queue(id, true)
			},
			"finish or fail": func() {
				fails := rapid.Bool().Draw(rt, "fails")
				if fails && len(pending) > 0 {
					a.streams.Forget(pending[0].id)
					r.err[pending[0].id] = errors.New("refused")
				}
				// Cancelled downloads still end here; they must change nothing.
				ending := work
				work = nil
				for _, fn := range ending {
					fn()
				}
				clear(r.err)
				if len(pending) == 0 {
					return
				}
				if !fails {
					saved = append([]entry{pending[0]}, saved...)
				}
				pending = pending[1:]
			},
			"remove a song": func() {
				id := songs.Draw(rt, "song")
				a.removeDownload(id)
				same := func(e entry) bool { return e.id == id }
				pending, saved = drop(pending, same), drop(saved, same)
			},
			"remove or cancel a playlist": func() {
				id := playlists.Draw(rt, "playlist")
				a.removeCollectionDownload(id)
				tracks := lists[id]
				delete(lists, id)
				unwanted := func(e entry) bool { return !e.single && slices.Contains(tracks, e.id) && !listed(e.id) }
				pending, saved = drop(pending, unwanted), drop(saved, unwanted)
			},
		}
		names := slices.Sorted(maps.Keys(steps))
		for range rapid.IntRange(1, 25).Draw(rt, "steps") {
			name := rapid.SampledFrom(names).Draw(rt, "step")
			steps[name]()

			var gotSaved, gotPending []entry
			for _, song := range a.downloads.lib.Songs {
				gotSaved = append(gotSaved, entry{song.Item.VideoID, song.Single})
			}
			if a.downloads.job.busy() {
				gotPending = append(gotPending, entry{a.downloads.active.item.VideoID, a.downloads.active.single})
			}
			for _, p := range a.downloads.queue {
				gotPending = append(gotPending, entry{p.item.VideoID, p.single})
			}
			must(rt, slices.Equal(gotSaved, saved), "after %q: saved %v, want %v", name, gotSaved, saved)
			must(rt, slices.Equal(gotPending, pending), "after %q: downloading %v, want %v", name, gotPending, pending)
			must(rt, held == min(len(pending), 1), "after %q: the app is kept running %d times with %d songs to go", name, held, len(pending))
			for _, id := range songIDs {
				must(rt, a.isDownloaded(id) == (find(saved, id) >= 0), "after %q: isDownloaded(%q) = %v", name, id, a.isDownloaded(id))
				must(rt, a.downloading(id) == (find(pending, id) >= 0), "after %q: downloading(%q) = %v", name, id, a.downloading(id))
			}
			for _, id := range playlistIDs {
				tracks, ok := lists[id]
				collection, _ := a.downloads.lib.Collection(id)
				must(rt, slices.Equal(collection.Tracks, tracks), "after %q: %s lists %q, want %q", name, id, collection.Tracks, tracks)
				wantDone, wantBusy := 0, false
				for _, song := range tracks {
					if find(saved, song) >= 0 {
						wantDone++
					}
					wantBusy = wantBusy || find(pending, song) >= 0
				}
				done, total, known, busy := a.collectionDownload(id)
				must(rt, done == wantDone && total == len(tracks) && known == ok && busy == wantBusy, "after %q: %s shows %d/%d saved=%v busy=%v, want %d/%d %v %v", name, id, done, total, known, busy, wantDone, len(tracks), ok, wantBusy)
			}
		}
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
	b.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: &switchable{mode: "offline"}}})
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
		must(rt, tt.Click("Download") == nil, "no Download: %q", tt.Texts())
		tt.Frame()
		a.downloads.writer.Wait()
		must(rt, tt.HasText("Downloaded") && len(audioFiles(t, dir)) == 1, "the album did not download: files=%q texts=%q", audioFiles(t, dir), tt.Texts())
		must(rt, tt.Click("Downloads") == nil, "no Downloads: %q", tt.Texts())
		tt.Frame()
		a.router.Back()
		tt.Frame()
		must(rt, a.path() == "/album/MPREb_test" && !tt.HasText("Albums and playlists") && tt.HasText("Album Track One"), "the album page took the Downloads content: path=%q texts=%q", a.path(), tt.Texts())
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
		must(rt, tb.HasText("Deep Focus") && tb.HasText("Album Track One"), "the Downloads page should list the album and its song: %q", tb.Texts())
		must(rt, tb.Click("Deep Focus") == nil, "no album: %q", tb.Texts())
		tb.Frame()
		must(rt, b.path() == "/album/MPREb_test" && tb.HasText("Album Track One"), "the album should open from its download: path=%q texts=%q", b.path(), tb.Texts())
		must(rt, tb.Click("Album Track One") == nil, "no album song: %q", tb.Texts())
		tb.Frame()
		must(rt, b.current.Peek().VideoID == "vid-3" && b.playErr.Peek() == "" && !offline.asked("vid-3"), "the song should play from its download: current=%q err=%q resolved=%v", b.current.Peek().VideoID, b.playErr.Peek(), offline.asked("vid-3"))
		b.player.Stop()
		must(rt, tb.Click("Downloaded") == nil, "no Downloaded: %q", tb.Texts())
		tb.Frame()
		b.downloads.writer.Wait()
		must(rt, len(audioFiles(t, dir)) == 0 && tb.HasText("Download"), "removing the download left files=%q texts=%q", audioFiles(t, dir), tb.Texts())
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
		must(rt, len(audioFiles(bt, dir)) == 0, "opening an undownloaded playlist saved %q", audioFiles(bt, dir))
		must(rt, tt.Click("Download") == nil, "no Download: %q", tt.Texts())
		tt.Frame()
		a.downloads.writer.Wait()
		must(rt, tt.HasText("Downloaded") && len(audioFiles(bt, dir)) == 1, "the playlist did not download: files=%q texts=%q", audioFiles(bt, dir), tt.Texts())
		fakePlaylistGrows.Store(true)
		for range opens {
			must(rt, tt.Click("Downloads") == nil, "no Downloads: %q", tt.Texts())
			tt.Frame()
			a.pages.Clear()
			must(rt, tt.Click("Growing Playlist") == nil, "no playlist: %q", tt.Texts())
			tt.Frame()
			a.downloads.writer.Wait()
		}
		must(rt, tt.HasText("Growing Track Two") && tt.HasText("Downloaded") && len(audioFiles(bt, dir)) == 2, "the new song was not downloaded: files=%q texts=%q", audioFiles(bt, dir), tt.Texts())
		collection, ok := a.downloads.lib.Collection("VLPL_grows")
		must(rt, ok && slices.Equal(collection.Tracks, []string{"grow-one", "grow-two"}), "collection=%#v, want both songs in the playlist's order", collection)
		must(rt, r.count("grow-one") == 1 && r.count("grow-two") == 1, "songs were fetched %d and %d times, want once each", r.count("grow-one"), r.count("grow-two"))
		page, ok := a.offlinePage("VLPL_grows")
		must(rt, ok, "the playlist has no offline page")
		var titles []string
		for _, item := range page.Items {
			titles = append(titles, item.Title)
		}
		must(rt, slices.Equal(titles, []string{"Growing Track One", "Growing Track Two"}), "the offline page holds %q, want both songs", titles)
	})
}
