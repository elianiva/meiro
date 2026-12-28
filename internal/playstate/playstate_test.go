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
		queue, position      []byte
		index                int
		own, moved           time.Duration // the position in the queue's file and in the other
		queueSave, movedSave int           // the save of the queue that each file belongs to
	}
	rapid.Check(t, func(t *rapid.T) {
		_ = os.Remove(path)
		_ = os.RemoveAll(beside)
		w := Writer{Path: path}
		var now version
		var versions []version
		var waiting time.Duration // a position that no write has reached yet
		write := func() {
			w.Wait()
			if waiting > 0 {
				now.moved, now.movedSave, waiting = waiting, now.queueSave, 0
			}
			now.queue, _ = os.ReadFile(path)
			now.position, _ = os.ReadFile(beside)
			versions = append(versions, now)
		}
		for i := range rapid.IntRange(2, 8).Draw(t, "saves") {
			position := time.Duration(rapid.Int64Range(1, int64(time.Hour)).Draw(t, "position"))
			if i == 0 || rapid.Bool().Draw(t, "queue changed") {
				// Queues of the same songs, so only the stamp tells them apart.
				now.index, now.own, now.queueSave = rapid.IntRange(0, 2).Draw(t, "index"), position, i
				waiting = 0
				w.Save(State{Items: []youtube.MusicItem{{VideoID: "a"}, {VideoID: "a"}, {VideoID: "b"}}, RecStart: -1, Index: now.index, Position: position})
			} else {
				w.SavePosition(position)
				waiting = position
			}
			if !rapid.Bool().Draw(t, "saved again before the write") {
				write()
			}
		}
		write()
		// Without a crash the last save counts.
		want := now.own
		if now.position != nil && now.movedSave == now.queueSave {
			want = now.moved
		}
		got := Load(path)
		expect(t, len(got.Items) == 3 && got.Index == now.index && got.Position == want, "loaded %d at %v, want %d at %v", got.Index, got.Position, now.index, want)

		queue := rapid.SampledFrom(versions).Draw(t, "queue file")
		other := rapid.SampledFrom(versions).Draw(t, "position file")
		data, want := other.position, queue.own
		damage := rapid.SampledFrom([]string{"none", "truncated", "missing", "a folder"}).Draw(t, "damage")
		if data == nil {
			damage = "missing"
		}
		expect(t, os.WriteFile(path, queue.queue, 0o600) == nil && os.RemoveAll(beside) == nil, "preparing the files")
		switch damage {
		case "none":
			if other.movedSave == queue.queueSave {
				want = other.moved
			}
			expect(t, os.WriteFile(beside, data, 0o400) == nil, "writing the position")
		case "truncated":
			data = data[:rapid.IntRange(0, len(data)-1).Draw(t, "length")]
			expect(t, os.WriteFile(beside, data, 0o600) == nil, "writing the position")
		case "a folder":
			expect(t, os.Mkdir(beside, 0o700) == nil, "making the folder")
		}
		got = Load(path)
		expect(t, len(got.Items) == 3 && got.Index == queue.index && got.Position == want, "%s: loaded %d at %v, want %d at %v", damage, got.Index, got.Position, queue.index, want)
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
		w.Save(State{Items: []youtube.MusicItem{{VideoID: "a"}, {VideoID: "b"}}, RecStart: -1, Index: 1})
		w.Wait()
		position := time.Duration(0)
		move := func() {
			position += time.Second
			w.SavePosition(position)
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
