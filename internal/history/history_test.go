package history

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func expect(t rapid.TB, ok bool, format string, args ...any) {
	if !ok {
		t.Fatalf(format, args...)
	}
}

func TestSummarizeCountsOnlyTheRequestedRange(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		days := rapid.IntRange(1, 10).Draw(t, "days")
		cutoff := time.Date(2026, 3, 10-days+1, 0, 0, 0, 0, time.UTC)
		entries := rapid.SliceOfN(rapid.Custom(func(t *rapid.T) Entry {
			id := rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, "id")
			return Entry{VideoID: id, Title: id, Artist: rapid.SampledFrom([]string{"X", "Y"}).Draw(t, "artist"), PlayedAt: cutoff.Add(time.Duration(rapid.IntRange(-2, days-1).Draw(t, "day"))*24*time.Hour + time.Duration(rapid.IntRange(0, 23).Draw(t, "hour"))*time.Hour)}
		}), 0, 15).Draw(t, "entries")
		plays, artists, byDay, played := map[string]int{}, map[string]int{}, make([]int, days), 0
		for _, e := range entries {
			if e.PlayedAt.Before(cutoff) {
				continue
			}
			played++
			plays[e.VideoID]++
			artists[e.Artist]++
			byDay[int(e.PlayedAt.Sub(cutoff)/(24*time.Hour))]++
		}
		s := Summarize(entries, time.Date(2026, 3, 10, 15, 0, 0, 0, time.UTC), days)
		expect(t, s.Plays == played && s.Artists == len(artists) && len(s.ByDay) == days, "summary %+v", s)
		for d, day := range s.ByDay {
			expect(t, day.Day.Equal(cutoff.AddDate(0, 0, d)) && day.Plays == byDay[d], "day %d = %+v, want %d plays", d, day, byDay[d])
		}
		var top int
		for i, c := range s.TopTracks {
			top += c.Plays
			expect(t, plays[c.Title] == c.Plays && (i == 0 || s.TopTracks[i-1].Plays >= c.Plays), "top tracks %+v", s.TopTracks)
		}
		expect(t, len(s.TopTracks) == len(plays) && len(s.TopArtists) == len(artists) && top == played, "top %+v, want %d plays", s.TopTracks, played)
	})
}

func TestGroupByDayFollowsTheLocationAndKeepsNewestFirst(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		loc := time.FixedZone("zone", rapid.IntRange(-12, 14).Draw(t, "offset")*3600)
		offsets := rapid.SliceOfN(rapid.IntRange(0, 4000), 0, 10).Draw(t, "offsets")
		slices.Sort(offsets)
		var entries []Entry
		for i, m := range offsets {
			entries = append(entries, Entry{VideoID: fmt.Sprint(i), PlayedAt: time.Date(2026, 3, 9, 0, 0, 0, 0, loc).Add(time.Duration(m) * time.Minute)})
		}
		got := GroupByDay(entries, loc)
		var want []DayGroup
		for i := len(entries) - 1; i >= 0; i-- {
			at := entries[i].PlayedAt.In(loc)
			day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, loc)
			if len(want) == 0 || !want[len(want)-1].Day.Equal(day) {
				want = append(want, DayGroup{Day: day})
			}
			want[len(want)-1].Entries = append(want[len(want)-1].Entries, entries[i])
		}
		expect(t, reflect.DeepEqual(got, want), "groups %+v, want %+v", got, want)
	})
}

func TestAppendCapsAndRoundTripsThroughTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	rapid.Check(t, func(t *rapid.T) {
		base := rapid.IntRange(MaxEntries-2, MaxEntries+2).Draw(t, "base")
		old := make([]Entry, base)
		for i := range old {
			old[i] = Entry{VideoID: fmt.Sprintf("old%d", i)}
		}
		add := rapid.SliceOfN(rapid.Map(rapid.SampledFrom([]string{"a", "b", "c", ""}), func(id string) Entry { return Entry{VideoID: id} }), 0, 4).Draw(t, "add")
		want := append(slices.Clone(old), add...)
		want = want[max(0, len(want)-MaxEntries):]
		got := Append(old, add...)
		expect(t, slices.Equal(got, want), "append left %d entries, want %d", len(got), len(want))
		expect(t, Write(path, got[:2]) == nil, "write history")
		expect(t, slices.Equal(Read(path), got[:2]), "read back differs")
	})
}

func TestWriterKeepsTheLatestSaveOfACopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	rapid.Check(t, func(t *rapid.T) {
		w, want := Writer{}, []Entry(nil)
		for range rapid.IntRange(1, 20).Draw(t, "saves") {
			batch := rapid.SliceOfN(rapid.Map(rapid.SampledFrom([]string{"a", "b", "c"}), func(id string) Entry { return Entry{VideoID: id} }), 1, 3).Draw(t, "batch")
			want = slices.Clone(batch)
			w.Save(path, batch)
			batch[0].VideoID = "changed"
		}
		w.Wait()
		expect(t, slices.Equal(Read(path), want), "writer left %+v, want %+v", Read(path), want)
	})
}

func fullHistory() []Entry {
	var h []Entry
	for i := range MaxEntries {
		h = Append(h, Entry{VideoID: fmt.Sprintf("dQw4w9WgX%02d", i%100), Title: "A fairly long track title (Remastered 2011)", Artist: "Some Artist & Another Artist", PlayedAt: time.Now().Add(-time.Duration(i) * time.Hour)})
	}
	return h
}

func BenchmarkWrite(b *testing.B) {
	h, path := fullHistory(), filepath.Join(b.TempDir(), "history.json")
	b.ReportAllocs()
	for b.Loop() {
		if err := Write(path, h); err != nil {
			b.Fatal(err)
		}
	}
	info, _ := os.Stat(path)
	b.ReportMetric(float64(info.Size())/1024, "file-KB")
}

func BenchmarkRead(b *testing.B) {
	path := filepath.Join(b.TempDir(), "history.json")
	if err := Write(path, fullHistory()); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if got := Read(path); len(got) != MaxEntries {
			b.Fatalf("read %d entries", len(got))
		}
	}
}

func BenchmarkSummarize(b *testing.B) {
	h, now := fullHistory(), time.Now()
	b.ReportAllocs()
	for b.Loop() {
		Summarize(h, now, 30)
	}
}
