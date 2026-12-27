package playstate

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/elianiva/meiro/youtube"
)

func expect(t rapid.TB, ok bool, format string, args ...any) {
	if !ok {
		t.Fatalf(format, args...)
	}
}

func TestWriterAndLoadRoundTripWindowedQueuesWithUnknownDurationsAndPosition(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	empty := func(p string) bool { s := Load(p); return s.Empty() }
	rapid.Check(t, func(t *rapid.T) {
		items := rapid.SliceOfNDistinct(rapid.Custom(func(t *rapid.T) youtube.MusicItem {
			return youtube.MusicItem{VideoID: fmt.Sprintf("v%d", rapid.IntRange(0, 999).Draw(t, "id")), Title: rapid.String().Draw(t, "title"), Duration: rapid.SampledFrom([]string{"", "live", "?"}).Draw(t, "duration"), Byline: rapid.Ptr(rapid.Just(youtube.TrackByline{Parts: []youtube.BylinePart{{Text: "Band", BrowseID: "UCband"}, {Text: " • "}, {Text: "Record", BrowseID: "MPREb_x"}}}), true).Draw(t, "byline")}
		}), 1, 60, func(i youtube.MusicItem) string { return i.VideoID }).Draw(t, "items")
		index := rapid.IntRange(0, len(items)-1).Draw(t, "index")
		start := max(index-MaxHistoryItems, 0)
		s := State{Items: items, Index: index, RecStart: rapid.IntRange(0, len(items)-1).Draw(t, "rec"), Source: rapid.String().Draw(t, "source"), Position: time.Duration(rapid.Int64Range(0, int64(time.Hour)).Draw(t, "position"))}
		s.PlayNext = rapid.SampledFrom([]string{"", items[start].VideoID}).Draw(t, "next")
		w := Writer{Path: path}
		w.Save(s)
		w.Wait()
		got := Load(path)
		expect(t, reflect.DeepEqual(got.Items, items[start:]) && got.Index == index-start && got.RecStart == max(s.RecStart-start, 0) && got.PlayNext == s.PlayNext && got.Source == s.Source && got.Position == s.Position, "loaded %+v, want %+v", got, s)
		expect(t, os.WriteFile(path, []byte("not json "+rapid.String().Draw(t, "garbage")), 0o600) == nil && empty(path), "garbage state restored")
		expect(t, empty(path+".missing"), "missing state restored")
	})
}

func TestRestoreDropsGeneratedUpcomingVideosAndKeepsTheSavedIndex(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		items := rapid.SliceOfN(rapid.Map(rapid.SampledFrom([]string{"a", "b", "c", ""}), func(id string) youtube.MusicItem { return youtube.MusicItem{VideoID: id} }), 1, 5).Draw(t, "items")
		index := rapid.IntRange(-1, len(items)+1).Draw(t, "index")
		got := State{Items: items, Index: index, RecStart: -1}.sanitize()
		if index < 0 || index >= len(items) || items[index].VideoID == "" {
			expect(t, got.Empty(), "invalid current track restored %+v", got)
			return
		}
		kept := slices.DeleteFunc(slices.Clone(items), func(item youtube.MusicItem) bool { return item.VideoID == "" })
		before := len(slices.DeleteFunc(slices.Clone(items[:index]), func(item youtube.MusicItem) bool { return item.VideoID == "" }))
		expect(t, slices.Equal(got.Items, kept) && got.Index == before && got.Items[got.Index].VideoID == items[index].VideoID, "restored %+v, want %d items at %d", got, len(kept), before)
	})
}

// A crash, a damaged file or an older Meiro can leave any version of one file
// beside any version of the other.
func TestAPositionAppliesOnlyToTheQueueItWasSavedFor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	beside := filepath.Join(filepath.Dir(path), "playback-position.json")
	type version struct {
		queue, place         []byte
		queueSave, placeSave int
		own, moved           State // where the queue file and the position file say playback is
	}
	rapid.Check(t, func(t *rapid.T) {
		_ = os.Remove(path)
		_ = os.Remove(beside)
		w := Writer{Path: path}
		var now version
		var versions []version
		where := func(n int) State {
			return State{Index: rapid.IntRange(0, n-1).Draw(t, "index"), Position: time.Duration(rapid.Int64Range(1, int64(time.Hour)).Draw(t, "position")), Episodes: []Episode{{VideoID: "e", Position: time.Duration(rapid.IntRange(1, 9).Draw(t, "episode"))}}}
		}
		for i := range rapid.IntRange(2, 8).Draw(t, "saves") {
			s := where(3)
			if i == 0 || rapid.Bool().Draw(t, "queue changed") {
				// Queues of the same songs, so only the stamp tells them apart.
				s.Items, s.RecStart = []youtube.MusicItem{{VideoID: "a"}, {VideoID: "a"}, {VideoID: "b"}}, -1
				w.Save(s)
				now.queueSave, now.own = i, s
			} else {
				w.SavePlace(Place{Index: s.Index, VideoID: now.own.Items[s.Index].VideoID, Position: s.Position, Episodes: s.Episodes})
				now.placeSave, now.moved = now.queueSave, s
			}
			w.Wait()
			now.queue, _ = os.ReadFile(path)
			now.place, _ = os.ReadFile(beside)
			versions = append(versions, now)
		}
		queue := rapid.SampledFrom(versions).Draw(t, "queue file")
		place := rapid.SampledFrom(versions).Draw(t, "position file")
		data := place.place
		whole := len(data) > 0
		if whole && rapid.Bool().Draw(t, "truncated") {
			data, whole = data[:rapid.IntRange(0, len(data)-1).Draw(t, "length")], false
		}
		expect(t, os.WriteFile(path, queue.queue, 0o600) == nil, "writing the queue")
		if data == nil {
			_ = os.Remove(beside)
		} else {
			expect(t, os.WriteFile(beside, data, 0o600) == nil, "writing the position")
		}
		want := queue.own
		if whole && place.placeSave == queue.queueSave {
			want = place.moved
		}
		got := Load(path)
		expect(t, len(got.Items) == 3 && got.Index == want.Index && got.Position == want.Position && slices.Equal(got.Episodes, want.Episodes), "loaded %d at %v with %v, want %d at %v with %v", got.Index, got.Position, got.Episodes, want.Index, want.Position, want.Episodes)
	})
}

func TestAQueueThatCouldNotBeWrittenIsWrittenWithTheNextPosition(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "folder")
	path := filepath.Join(folder, "playback.json")
	rapid.Check(t, func(t *rapid.T) {
		_ = os.RemoveAll(folder)
		_ = os.RemoveAll(folder + ".away")
		w := Writer{Path: path}
		w.Save(State{Items: []youtube.MusicItem{{VideoID: "old"}}, RecStart: -1, Position: time.Second})
		w.Wait()
		// A file where the folder should be refuses every write.
		expect(t, os.Rename(folder, folder+".away") == nil && os.WriteFile(folder, nil, 0o600) == nil, "blocking the folder")
		w.Save(State{Items: []youtube.MusicItem{{VideoID: "a"}, {VideoID: "b"}}, RecStart: -1})
		w.Wait()
		position := time.Duration(0)
		move := func() {
			position += time.Second
			w.SavePlace(Place{Index: 1, VideoID: "b", Position: position})
			w.Wait()
		}
		for range rapid.IntRange(0, 3).Draw(t, "refused positions") {
			move()
		}
		expect(t, os.Remove(folder) == nil && os.Rename(folder+".away", folder) == nil, "freeing the folder")
		old := Load(path)
		expect(t, old.Items[0].VideoID == "old" && old.Position == time.Second, "the refused writes left %+v", old)
		move()
		got := Load(path)
		expect(t, len(got.Items) == 2 && got.Index == 1 && got.Position == position, "loaded %+v, want song b at %v", got, position)
	})
}
