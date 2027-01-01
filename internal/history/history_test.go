package history

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func expect(t tear.TB, ok bool, format string, args ...any) {
	if !ok {
		t.Fatalf(format, args...)
	}
}

func TestSummarizeCountsOnlyTheRequestedRange(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		days := tear.IntRange(1, 10).Draw(t, "days")
		cutoff := time.Date(2026, 3, 10-days+1, 0, 0, 0, 0, time.UTC)
		// Where the listener was for a play changes nothing about its day here.
		zones := []*time.Location{time.UTC, time.FixedZone("west", -8*3600), time.FixedZone("east", 9*3600)}
		entries := tear.SliceOfN(tear.Custom(func(t *tear.T) Entry {
			id := tear.SampledFrom([]string{"a", "b", "c"}).Draw(t, "id")
			return Entry{VideoID: id, Title: id, Artist: tear.SampledFrom([]string{"X", "Y"}).Draw(t, "artist"), PlayedAt: cutoff.Add(time.Duration(tear.IntRange(-2, days-1).Draw(t, "day"))*24*time.Hour + time.Duration(tear.IntRange(0, 23).Draw(t, "hour"))*time.Hour).In(tear.SampledFrom(zones).Draw(t, "zone"))}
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
			abroad := slices.ContainsFunc(entries, func(e Entry) bool { return e.PlayedAt.Location() != time.UTC })
			t.KnownBug(abroad && day.Plays != byDay[d], "stats-day-of-other-time-zone", "day %d = %+v, want %d plays", d, day, byDay[d])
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
	tear.Check(t, func(t *tear.T) {
		loc := time.FixedZone("zone", tear.IntRange(-12, 14).Draw(t, "offset")*3600)
		offsets := tear.SliceOfN(tear.IntRange(0, 4000), 0, 10).Draw(t, "offsets")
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

// A day has its own date in every time zone, also where summer time starts at
// midnight, so that the day has no such hour.
func TestDaysKeepTheirDateWhenClocksChange(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		zone := tear.SampledFrom([]string{"America/Havana", "America/Santiago", "Asia/Beirut", "Africa/Cairo", "Europe/London", "America/New_York"}).Draw(t, "zone")
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Skip(err)
		}
		played := time.Date(2025, 1, 1, 12, 0, 0, 0, loc).AddDate(0, 0, tear.IntRange(0, 729).Draw(t, "day"))
		days := tear.IntRange(1, 30).Draw(t, "days")
		entries := []Entry{{VideoID: "a", PlayedAt: played}}
		date := func(at time.Time) string { return at.Format(time.DateOnly) }
		check := func(what string, got, want time.Time) {
			t.KnownBug(date(got) != date(want) && got.Hour() == 23, "day-without-midnight", "%s in %s is %v, want %s", what, zone, got, date(want))
			expect(t, date(got) == date(want), "%s in %s is %v, want %s", what, zone, got, date(want))
		}
		check("the group", GroupByDay(entries, loc)[0].Day, played)
		for i, d := range Summarize(entries, played, days).ByDay {
			check(fmt.Sprintf("bar %d of %d", i, days), d.Day, played.AddDate(0, 0, i-days+1))
		}
	})
}

func TestAppendCapsAndRoundTripsThroughTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	tear.Check(t, func(t *tear.T) {
		base := tear.IntRange(MaxEntries-2, MaxEntries+2).Draw(t, "base")
		old := make([]Entry, base)
		for i := range old {
			old[i] = Entry{VideoID: fmt.Sprintf("old%d", i)}
		}
		add := tear.SliceOfN(tear.Map(tear.SampledFrom([]string{"a", "b", "c", ""}), func(id string) Entry { return Entry{VideoID: id} }), 0, 4).Draw(t, "add")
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
	tear.Check(t, func(t *tear.T) {
		w, want := Writer{}, []Entry(nil)
		for range tear.IntRange(1, 20).Draw(t, "saves") {
			batch := tear.SliceOfN(tear.Map(tear.SampledFrom([]string{"a", "b", "c"}), func(id string) Entry { return Entry{VideoID: id} }), 1, 3).Draw(t, "batch")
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
