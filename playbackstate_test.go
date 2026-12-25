package main

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/elianiva/meiro/internal/playstate"
	"github.com/elianiva/meiro/youtube"
)

func TestGeneratedQueuesRoundTripThroughTheStore(tb *testing.T) {
	path := filepath.Join(tb.TempDir(), "playback.json")
	rapid.Check(tb, func(t *rapid.T) {
		chosen, generated := rapid.IntRange(1, 6).Draw(t, "chosen"), rapid.IntRange(0, 6).Draw(t, "generated")
		index := rapid.IntRange(0, chosen-1).Draw(t, "index")
		position := time.Duration(rapid.IntRange(1, 600).Draw(t, "position")) * time.Second
		items := make([]youtube.MusicItem, chosen+generated)
		for i := range items {
			items[i] = youtube.MusicItem{VideoID: fmt.Sprintf("t%d", i), Title: fmt.Sprintf("Track %d", i), Duration: "2:00"}
		}
		q := newQueue()
		q.replace(items[0], items[:chosen], 0, "Mix")
		q.appendGenerated(items[chosen:])
		q.moveTo(index)
		writer := playstate.Writer{Path: path}
		writer.Save(q.state(position))
		writer.Wait()
		got := playstate.Load(path)
		wantRec := -1
		if generated > 0 {
			wantRec = chosen
		}
		if !slices.Equal(got.Items, items) || got.Index != index || got.RecStart != wantRec || got.Position != position || got.Source != "Mix" {
			t.Fatalf("round trip changed the queue: got %+v, want %+v at %d, boundary %d, position %v", got, items, index, wantRec, position)
		}
	})
}

func TestRestoringDropsUpcomingVideosAndStaysPaused(tb *testing.T) {
	path := filepath.Join(tb.TempDir(), "playback.json")
	a, r := playbackApp(tb)
	rapid.Check(tb, func(t *rapid.T) {
		chosen := rapid.IntRange(1, 4).Draw(t, "chosen")
		index := rapid.IntRange(0, chosen-1).Draw(t, "index")
		position := time.Duration(rapid.IntRange(0, 120).Draw(t, "position")) * time.Second
		var items, want []youtube.MusicItem
		gen := map[string]struct{}{}
		for i := range chosen {
			item := youtube.MusicItem{VideoID: fmt.Sprintf("c%d", i), Title: fmt.Sprintf("Chosen %d", i)}
			items, want = append(items, item), append(want, item)
		}
		for i := range rapid.IntRange(1, 4).Draw(t, "generated") {
			kind := youtube.KindVideo
			if i == 0 || rapid.Bool().Draw(t, "video") {
				kind = youtube.KindTrack
			}
			item := youtube.MusicItem{VideoID: fmt.Sprintf("g%d", i), Kind: kind}
			items = append(items, item)
			if kind == youtube.KindTrack {
				want, gen[item.VideoID] = append(want, item), struct{}{}
			}
		}
		writer := playstate.Writer{Path: path}
		writer.Save(playstate.State{Items: items, Index: index, RecStart: chosen, Source: "Mix", Position: position})
		writer.Wait()
		a.restorePlayback(path)
		wantRec := -1
		if len(want) > chosen {
			wantRec = chosen
		}
		if !slices.Equal(ids(a.queue.items()), ids(want)) || a.queue.index() != index || a.current.Peek().VideoID != items[index].VideoID || a.queue.recStart() != wantRec || a.queue.source() != "Mix" || !maps.Equal(a.queue.data().generated, gen) || a.player.Active() || a.stream.busy() || r.count(items[index].VideoID) != 0 || a.playbackPosition() != position {
			t.Fatalf("restored %v at %d, boundary %d, position %v; want %v at %d, boundary %d, position %v", ids(a.queue.items()), a.queue.index(), a.queue.recStart(), a.playbackPosition(), ids(want), index, wantRec, position)
		}
	})
}

func TestPlaybackResumesWhereItWasLeft(t *testing.T) {
	first, r := tonesApp(t, 30)
	path := filepath.Join(t.TempDir(), "playback.json")
	q := []youtube.MusicItem{{VideoID: "a", Duration: "0:30"}, {VideoID: "b", Duration: "0:30"}}
	first.playSave.writer.Path = path
	first.play(q[1], q)
	first.seek(12 * time.Second)
	first.persistPlayback()
	first.playSave.writer.Wait()
	second, r2 := playbackApp(t)
	r2.file = r.file
	second.restorePlayback(path)
	if got := second.scrub; got < 12 || got > 14 {
		t.Fatalf("the slider restored at %vs, want about 12s", got)
	}
	second.togglePlay()
	pollUntil(t, second, "the restored track", second.player.Playing)
	if got := second.player.Position(); got < 12*time.Second {
		t.Errorf("playing from %v, want from 12s on", got)
	}
}

func TestExitKeepsTheLastChangeWithoutWaitingOutTheDebounce(t *testing.T) {
	a, _ := playbackApp(t)
	path := filepath.Join(t.TempDir(), "playback.json")
	a.playSave.writer.Path = path
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	a.persistPlayback()
	a.queue.insert(youtube.MusicItem{VideoID: "late"}, false, false)
	start := time.Now()
	a.savePlayback(0)
	a.playSave.writer.Wait()
	if took := time.Since(start); took > time.Second {
		t.Errorf("flushing at exit took %v; it waited out the debounce", took)
	}
	if got := playstate.Load(path); fmt.Sprint(ids(got.Items)) != "[a b c late]" {
		t.Errorf("the last change was lost: %v", ids(got.Items))
	}
}

func TestARestartContinuesAnUnfinishedPlaylist(t *testing.T) {
	first, _ := playbackApp(t)
	songs := make([]youtube.MusicItem, 100)
	for i := range songs {
		songs[i] = youtube.MusicItem{VideoID: fmt.Sprintf("track-%d", i), Title: fmt.Sprintf("Track %d", i), Duration: "3:00"}
	}
	first.queue.replace(songs[0], songs, 0, "Large playlist")
	first.queue.setPlaylistMore("playlist-tracks")
	path := filepath.Join(t.TempDir(), "playback.json")
	writer := playstate.Writer{Path: path}
	writer.Save(first.queue.state(time.Second))
	writer.Wait()
	second, _ := playbackApp(t)
	second.restorePlayback(path)
	tt := newTester(t, second.view, 1000, 700)
	if err := tt.Click("Play"); err != nil {
		t.Fatal(err)
	}
	if second.queue.len() != 146 || second.queue.remaining() != 145 || second.current.Peek().VideoID != "track-0" || second.queue.playlistMore() != "" {
		t.Fatalf("resumed playlist: current=%q queue=%d remaining=%d more=%q", second.current.Peek().VideoID, second.queue.len(), second.queue.remaining(), second.queue.playlistMore())
	}
}
