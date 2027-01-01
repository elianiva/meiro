package main

import (
	"context"
	"log"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/elianiva/meiro/internal/history"
	"github.com/elianiva/meiro/youtube"
)

const (
	historyRemoteTTL     = 5 * time.Minute
	historyRemoteTimeout = time.Minute
)

// remoteShelf is one shelf of the YouTube Music account history. YouTube names
// the shelf ("Today", "Yesterday", "This week", ...) but does not say when
// inside it a play happened.
type remoteShelf struct {
	title string
	items []youtube.MusicItem
}

type remoteHistoryState struct {
	shelves []remoteShelf
	at      time.Time
	failed  bool
	task    task
}

func (s *remoteHistoryState) reset() {
	s.task.stop()
	s.shelves, s.at, s.failed = nil, time.Time{}, false
}

func (a *app) openHistory() {
	a.loadHistory()
	a.loadRemoteHistory()
}

// loadRemoteHistory reads the account history in the background. It keeps the
// shelves for a while, so opening History again, or going back to it, does not
// ask YouTube every time.
func (a *app) loadRemoteHistory() {
	h := &a.historyRemote
	if !a.signedIn() {
		if len(h.shelves) > 0 || !h.at.IsZero() {
			h.reset()
			a.bumpHistory()
		}
		return
	}
	fresh := !h.at.IsZero() && time.Since(h.at) < historyRemoteTTL &&
		history.CalendarDay(h.at) == history.CalendarDay(time.Now())
	if h.task.busy() || fresh {
		return
	}
	client := a.client()
	startTask(a, &h.task, historyRemoteTimeout, func(ctx context.Context) ([]remoteShelf, error) {
		result, err := client.GetHistory(ctx)
		if err != nil {
			return nil, err
		}
		return accountShelves(result), nil
	}, func(shelves []remoteShelf, err error) {
		a.bumpHistory()
		if err != nil {
			log.Printf("loading YouTube Music history: %v", err)
			h.failed = true
			return
		}
		h.shelves, h.at, h.failed = shelves, time.Now(), false
	})
}

func accountShelves(result *youtube.BrowseResult) []remoteShelf {
	shelves := make([]remoteShelf, 0, len(result.Sections))
	for _, section := range result.Sections {
		items := make([]youtube.MusicItem, 0, len(section.Items))
		for _, item := range section.Items {
			if item.VideoID != "" {
				items = append(items, item)
			}
		}
		if len(items) > 0 {
			shelves = append(shelves, remoteShelf{title: section.Title, items: items})
		}
	}
	return shelves
}

// syncHistoryPage rebuilds the rows when a play, a clear, the account history
// or the calendar day changes. It runs on every frame the page is shown.
func (a *app) syncHistoryPage() {
	p := a.page.Peek()
	now := time.Now()
	day := history.CalendarDay(now)
	if !p.loadedAt.IsZero() && p.historyRev == a.historyRev.Peek() && p.historyDay == day {
		return
	}
	p.historyRev, p.historyDay, p.loadedAt, p.rowsDirty = a.historyRev.Peek(), day, now, true
	if !a.historyLoaded.Peek() {
		p.feed = pageState{loading: true}
		return
	}
	merged := mergeHistory(a.history.Peek(), a.historyRemote.shelves, now)
	if len(merged) == 0 && a.signedIn() && a.historyRemote.failed {
		p.feed = pageState{err: "Could not load your YouTube Music history."}
		return
	}
	p.feed = pageState{sections: merged, partial: a.historyRemote.task.busy()}
}

// mergeHistory combines plays made in Meiro with the account history from
// YouTube. YouTube only says which shelf a play belongs to, so a local day is
// folded into the first shelf whose date range holds it. Plays of one song in
// the same section are shown once.
func mergeHistory(local []history.Entry, remote []remoteShelf, now time.Time) []youtube.MusicSection {
	type section struct {
		title  string
		start  time.Time
		end    time.Time
		known  bool
		order  int
		local  []history.Entry
		remote []youtube.MusicItem
	}
	sections := make([]*section, 0, len(remote)+len(local))
	for i, shelf := range remote {
		s := &section{title: shelf.title, remote: shelf.items, order: i}
		if start, end, ok := historyBucket(shelf.title, now); ok {
			s.start, s.end, s.known = start, end, true
		}
		sections = append(sections, s)
	}
	remoteCount := len(sections)
	for _, group := range history.GroupByDay(local, now.Location()) {
		var target *section
		for _, s := range sections[:remoteCount] {
			if s.known && !group.Day.Before(s.start) && !group.Day.After(s.end) {
				target = s
				break
			}
		}
		if target != nil {
			target.local = append(target.local, group.Entries...)
			continue
		}
		sections = append(sections, &section{
			title: historyDayLabel(group.Day, now),
			start: group.Day, end: group.Day, known: true,
			order: len(remote) + len(sections),
			local: group.Entries,
		})
	}

	// A shelf with a title we do not know has no date. Keep it in YouTube's
	// order by placing it after the oldest day of the shelf above it.
	previousStart := now
	for _, s := range sections {
		if s.known {
			previousStart = s.start
			continue
		}
		y, m, d := previousStart.Date()
		s.end = history.StartOfDay(y, m, d-1, now.Location())
		s.start = history.StartOfDay(y, m, d-30, now.Location())
		previousStart = s.start
	}
	sort.SliceStable(sections, func(i, j int) bool {
		if !sections[i].end.Equal(sections[j].end) {
			return sections[i].end.After(sections[j].end)
		}
		return sections[i].order < sections[j].order
	})

	out := make([]youtube.MusicSection, 0, len(sections))
	for _, s := range sections {
		items := make([]youtube.MusicItem, 0, len(s.local)+len(s.remote))
		seen := make(map[string]struct{}, cap(items))
		add := func(key string, item youtube.MusicItem) {
			if key == "" {
				return
			}
			if _, ok := seen[key]; ok {
				return
			}
			seen[key] = struct{}{}
			items = append(items, item)
		}
		sort.SliceStable(s.local, func(i, j int) bool {
			return s.local[i].PlayedAt.After(s.local[j].PlayedAt)
		})
		for _, entry := range s.local {
			add(entry.VideoID, historyItem(entry))
		}
		for _, item := range s.remote {
			add(item.VideoID, item)
		}
		if len(items) == 0 {
			continue
		}
		title := s.title
		if title == "" {
			title = "Earlier"
		}
		out = append(out, youtube.MusicSection{Title: title, Items: items})
	}
	return out
}

// historyBucket turns a YouTube shelf title into the days it covers. It returns
// false for a title it cannot place, such as a language other than English.
func historyBucket(label string, now time.Time) (time.Time, time.Time, bool) {
	y, m, d := now.Date()
	day := func(y int, m time.Month, d int) time.Time { return history.StartOfDay(y, m, d, now.Location()) }
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "today":
		return day(y, m, d), day(y, m, d), true
	case "yesterday":
		return day(y, m, d-1), day(y, m, d-1), true
	case "this week":
		return day(y, m, d-6), day(y, m, d-2), true
	case "last week":
		return day(y, m, d-13), day(y, m, d-7), true
	case "this month":
		start, end := day(y, m, 1), day(y, m, d-2)
		return start, end, !end.Before(start)
	case "last month":
		return day(y, m-1, 1), day(y, m, 0), true
	case "this year":
		start, end := day(y, 1, 1), day(y, m, d-2)
		return start, end, !end.Before(start)
	case "last year":
		return day(y-1, 1, 1), day(y-1, 12, 31), true
	}
	if y, m, ok := historyMonth(strings.TrimSpace(label), now); ok {
		return day(y, m, 1), day(y, m+1, 0), true
	}
	return time.Time{}, time.Time{}, false
}

func historyMonth(label string, now time.Time) (int, time.Month, bool) {
	for _, layout := range []string{"January 2006", "Jan 2006", "January", "Jan"} {
		parsed, err := time.Parse(layout, label)
		if err != nil {
			continue
		}
		year := parsed.Year()
		if layout == "January" || layout == "Jan" {
			year = now.Year()
			if parsed.Month() > now.Month() {
				year--
			}
		}
		return year, parsed.Month(), true
	}
	return 0, 0, false
}

func historyDayLabel(day, now time.Time) string {
	switch history.CalendarDay(now) - history.CalendarDay(day) {
	case 0:
		return "Today"
	case 1:
		return "Yesterday"
	}
	if day.Year() == now.Year() {
		return day.Format("Monday, 2 January")
	}
	return day.Format("Monday, 2 January 2006")
}

func historyItem(entry history.Entry) youtube.MusicItem {
	item := youtube.MusicItem{
		VideoID:   entry.VideoID,
		Title:     entry.Title,
		Subtitle:  entry.Artist,
		Artist:    entry.Artist,
		Thumbnail: entry.Thumbnail,
		Duration:  entry.Duration,
		Kind:      youtube.ItemKind(entry.Kind),
	}
	if item.Title == "" {
		item.Title = "Unknown track"
	}
	if item.Thumbnail == "" {
		item.Thumbnail = videoThumbnail(entry.VideoID)
	}
	return item
}

// videoThumbnail is the picture YouTube keeps for a video. Plays recorded
// before Meiro saved covers still get one.
func videoThumbnail(videoID string) string {
	if videoID == "" {
		return ""
	}
	return "https://i.ytimg.com/vi/" + url.PathEscape(videoID) + "/hqdefault.jpg"
}
