package main

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/playstate"
	"github.com/elianiva/meiro/youtube"
)

func TestGeneratedQueuesRoundTripThroughTheStore(tb *testing.T) {
	path := filepath.Join(tb.TempDir(), "playback.json")
	tear.Check(tb, func(t *tear.T) {
		chosen, generated := tear.IntRange(1, 6).Draw(t, "chosen"), tear.IntRange(0, 6).Draw(t, "generated")
		index := tear.IntRange(0, chosen-1).Draw(t, "index")
		position := time.Duration(tear.IntRange(1, 600).Draw(t, "position")) * time.Second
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
	tear.Check(tb, func(t *tear.T) {
		chosen := tear.IntRange(1, 4).Draw(t, "chosen")
		index := tear.IntRange(0, chosen-1).Draw(t, "index")
		position := time.Duration(tear.IntRange(0, 120).Draw(t, "position")) * time.Second
		var items, want []youtube.MusicItem
		gen := map[string]struct{}{}
		for i := range chosen {
			item := youtube.MusicItem{VideoID: fmt.Sprintf("c%d", i), Title: fmt.Sprintf("Chosen %d", i)}
			items, want = append(items, item), append(want, item)
		}
		for i := range tear.IntRange(1, 4).Draw(t, "generated") {
			kind := youtube.KindVideo
			if i == 0 || tear.Bool().Draw(t, "video") {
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
		if !slices.Equal(ids(a.queue.items()), ids(want)) || a.queue.index() != index || a.current.Peek().VideoID != items[index].VideoID || a.queue.recStart() != wantRec || a.queue.source() != "Mix" || !maps.Equal(recommendedIDs(a.queue.items()), gen) || a.player.Active() || a.stream.busy() || r.count(items[index].VideoID) != 0 || a.playbackPosition() != position {
			t.Fatalf("restored %v at %d, boundary %d, position %v; want %v at %d, boundary %d, position %v", ids(a.queue.items()), a.queue.index(), a.queue.recStart(), a.playbackPosition(), ids(want), index, wantRec, position)
		}
	})
}

func TestPlaybackResumesWhereItWasLeft(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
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
	})
}

func TestExitKeepsTheLastChangeWithoutWaitingOutTheDebounce(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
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
	})
}

func TestARestartContinuesAnUnfinishedPlaylist(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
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
	})
}

func TestOnlyAMovedPositionLeavesTheQueueFileAloneAndARestartFindsWhatPlayed(tb *testing.T) {
	a := newTestApp(tb)
	root := tb.TempDir()
	checks := 0
	tear.Check(tb, func(t *tear.T) {
		checks++
		path := filepath.Join(root, fmt.Sprint(checks), "playback.json")
		a.playSave = playbackSave{writer: playstate.Writer{Path: path}}
		a.episodes = nil
		made := 0
		song := func() youtube.MusicItem {
			made++
			return youtube.MusicItem{VideoID: fmt.Sprintf("v%d", made), Title: fmt.Sprintf("Song %d", made)}
		}
		songs := make([]youtube.MusicItem, tear.IntRange(1, 70).Draw(t, "songs"))
		for i := range songs {
			songs[i] = song()
		}
		position := time.Duration(0)
		save := func(step time.Duration) []byte {
			item := a.queue.current()
			a.current.Set(item)
			a.scrub, a.resumeID = position.Seconds(), item.VideoID
			a.savePlayback(step)
			a.playSave.writer.Wait()
			data, _ := os.ReadFile(path)
			return data
		}
		restartFinds := func(after string) {
			first := max(a.queue.index()-playstate.MaxHistoryItems, 0)
			var want []youtube.MusicItem
			var disliked []string
			for _, item := range a.queue.items()[first:] {
				if item.Like == youtube.Disliked {
					disliked = append(disliked, item.VideoID)
				}
				item.Like = youtube.LikeUnknown
				want = append(want, item)
			}
			got := playstate.Load(path)
			if !slices.Equal(got.Items, want) || got.Index != a.queue.index()-first || got.Position != position || !slices.Equal(got.Dislikes, disliked) || !slices.Equal(got.Episodes, a.episodes) {
				t.Fatalf("%s: a restart finds %v at %d, %v, disliked %v, episodes %v; want %v at %d, %v, disliked %v, episodes %v", after, ids(got.Items), got.Index, got.Position, got.Dislikes, got.Episodes, ids(want), a.queue.index()-first, position, disliked, a.episodes)
			}
		}
		a.queue.replace(songs[0], songs, 0, "Mix")
		file := save(positionStep)
		for range tear.IntRange(1, 12).Draw(t, "steps") {
			position += time.Duration(tear.IntRange(5, 60).Draw(t, "seconds")) * time.Second
			anySong := tear.IntRange(0, a.queue.len()-1)
			step := tear.SampledFrom([]string{"listen", "listen", "go to", "go to", "add", "play next", "remove", "move", "shuffle", "dislike", "learn about AI", "clear", "restart"}).Draw(t, "step")
			switch step {
			case "go to":
				a.queue.moveTo(anySong.Draw(t, "song"))
				position = time.Duration(tear.IntRange(0, 9).Draw(t, "seconds in")) * time.Second
				a.episodes = append(a.episodes, playstate.Episode{VideoID: "e", Position: time.Duration(len(a.episodes) + 1)})
			case "add", "play next":
				a.queue.insert(song(), step == "play next", true)
			case "remove":
				a.queue.remove(anySong.Draw(t, "song"))
			case "move":
				a.queue.shift(anySong.Draw(t, "song"), tear.SampledFrom([]int{-1, 1}).Draw(t, "by"))
			case "shuffle":
				a.queue.shuffleQueue()
			case "dislike":
				a.setLike(a.queue.at(anySong.Draw(t, "song")).VideoID, youtube.Disliked)
			case "learn about AI":
				a.rememberAIDisclosure(a.queue.at(anySong.Draw(t, "song")).VideoID, youtube.AIAlteredOrGenerated)
			case "clear":
				a.queue.clearUpcoming()
			case "restart":
				a.playSave = playbackSave{}
				a.restorePlayback(path)
				// The first write of a run is the whole queue, which no
				// position can go without.
				file = save(positionStep)
				restartFinds("playing on after a restart")
				position += positionStep
				step = "listen"
			}
			was := file
			file = save(positionStep)
			if step == "listen" && !bytes.Equal(was, file) {
				t.Fatal("a moved position wrote the queue again")
			}
			restartFinds(step)
		}
		// An older Meiro reads only the queue's file.
		position += time.Duration(tear.IntRange(0, 9).Draw(t, "seconds before quitting")) * time.Second
		save(0)
		_ = os.Remove(filepath.Join(filepath.Dir(path), "playback-position.json"))
		restartFinds("quit")
	})
}
