package history

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"slices"
	"sort"
	"time"

	"github.com/elianiva/meiro/internal/fsutil"
)

const MaxEntries = 5000

type Entry struct {
	VideoID   string    `json:"videoId"`
	Title     string    `json:"title,omitempty"`
	Artist    string    `json:"artist,omitempty"`
	Thumbnail string    `json:"thumbnail,omitempty"`
	Duration  string    `json:"duration,omitempty"`
	Kind      string    `json:"kind,omitempty"`
	PlayedAt  time.Time `json:"playedAt"`
}

func Append(history []Entry, entries ...Entry) []Entry {
	history = append(history, entries...)
	if len(history) > MaxEntries {
		history = slices.Delete(history, 0, len(history)-MaxEntries)
	}
	return history
}

// DayGroup holds the plays of one calendar day, newest first.
type DayGroup struct {
	Day     time.Time
	Entries []Entry
}

// GroupByDay splits plays into calendar days in loc, newest day first. A play
// stays on the day loc had when it happened, so a late night does not move a
// play to the next day. Entries are the order they were recorded in, newest
// first within each day.
func GroupByDay(entries []Entry, loc *time.Location) []DayGroup {
	// The groups are parts of one reversed copy, each clipped so that
	// appending to one leaves the next alone.
	newest := slices.Clone(entries)
	slices.Reverse(newest)
	var groups []DayGroup
	start, current := 0, 0
	for i := range newest {
		playedAt := newest[i].PlayedAt.In(loc)
		if day := CalendarDay(playedAt); i == 0 || day != current {
			y, m, d := playedAt.Date()
			groups, start, current = append(groups, DayGroup{Day: StartOfDay(y, m, d, loc)}), i, day
		}
		groups[len(groups)-1].Entries = newest[start : i+1 : i+1]
	}
	return groups
}

func Read(path string) []Entry {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("reading listening history: %v", err)
		}
		return nil
	}
	var entries []Entry
	if err := json.Unmarshal(data, &entries); err != nil {
		log.Printf("listening history in %s is not readable, starting fresh: %v", path, err)
		return nil
	}
	return entries
}

func Write(path string, entries []Entry) error {
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, data, 0o600)
}

type Writer struct{ fsutil.Writer }

func (w *Writer) Save(path string, entries []Entry) {
	if path == "" {
		return
	}
	entries = slices.Clone(entries)
	w.Writer.Save(0, "saving listening history", func() error { return Write(path, entries) })
}

type Day struct {
	Day   time.Time
	Plays int
}

type Count struct {
	Title  string
	Artist string
	Plays  int
}

type Summary struct {
	Plays      int
	Artists    int
	ByDay      []Day
	TopTracks  []Count
	TopArtists []Count
}

func Summarize(entries []Entry, now time.Time, days int) Summary {
	var summary Summary
	tracks := make(map[string]*Count)
	artists := make(map[string]*Count)
	summary.ByDay = make([]Day, days)
	y, m, d := now.Date()
	for i := range summary.ByDay {
		summary.ByDay[i].Day = StartOfDay(y, m, d-days+1+i, now.Location())
	}
	firstDay := CalendarDay(now) - days + 1
	for _, e := range entries {
		i := CalendarDay(e.PlayedAt.In(now.Location())) - firstDay
		if i < 0 {
			continue
		}
		summary.Plays++
		key := e.VideoID
		if key == "" {
			key = e.Title
		}
		tc := tracks[key]
		if tc == nil {
			tc = &Count{Title: e.Title, Artist: e.Artist}
			tracks[key] = tc
		}
		tc.Plays++
		if e.Artist != "" {
			ac := artists[e.Artist]
			if ac == nil {
				ac = &Count{Title: e.Artist}
				artists[e.Artist] = ac
			}
			ac.Plays++
		}
		if i < days {
			summary.ByDay[i].Plays++
		}
	}
	summary.Artists = len(artists)
	summary.TopTracks = top(tracks, 5)
	summary.TopArtists = top(artists, 5)
	return summary
}

func CalendarDay(t time.Time) int {
	y, m, d := t.Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

func top(counts map[string]*Count, n int) []Count {
	all := make([]Count, 0, len(counts))
	for _, c := range counts {
		all = append(all, *c)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Plays != all[j].Plays {
			return all[i].Plays > all[j].Plays
		}
		return all[i].Title < all[j].Title
	})
	return all[:min(len(all), n)]
}

// StartOfDay is the first instant of a date, which time.Date normalizes. Where
// summer time starts at midnight, the day has no 00:00, and time.Date can
// return 23:00 of the day before.
func StartOfDay(y int, m time.Month, d int, loc *time.Location) time.Time {
	start := time.Date(y, m, d, 0, 0, 0, 0, loc)
	if start.Hour() > 12 {
		_, start = start.ZoneBounds()
	}
	return start
}
