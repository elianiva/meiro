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
