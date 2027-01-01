package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/artwork"
	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/cookies"
	"github.com/elianiva/meiro/internal/history"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/youtube"
)

type integrationUI struct {
	t  tear.TB
	tt *ui.Tester
}

func (u integrationUI) click(s string) {
	u.t.Helper()
	click(u.t, u.tt, s)
}

func (u integrationUI) rightClick(s string) {
	u.t.Helper()
	if err := u.tt.RightClick(s); err != nil {
		u.t.Fatal(err)
	}
}

func (u integrationUI) frames(n int) {
	for range n {
		u.tt.Frame()
	}
}

func (u integrationUI) must(ok bool, format string, args ...any) {
	u.t.Helper()
	must(u.t, ok, format, args...)
}

func (u integrationUI) find(s string) ui.Rect {
	u.t.Helper()
	r, ok := u.tt.Find(s)
	u.must(ok, "missing %q in %q", s, u.tt.Texts())
	return r
}

func (u integrationUI) text(s string) {
	u.t.Helper()
	u.must(u.tt.HasText(s), "missing %q in %q", s, u.tt.Texts())
}

func (u integrationUI) noText(s string) {
	u.t.Helper()
	u.must(!u.tt.HasText(s), "unexpected %q in %q", s, u.tt.Texts())
}

func (u integrationUI) noFind(s string) {
	u.t.Helper()
	_, ok := u.tt.Find(s)
	u.must(!ok, "unexpected %q in %q", s, u.tt.Texts())
}

func signedInApp(t testing.TB) *app {
	a := newTestApp(t)
	signIn(t, a)
	return a
}

// integrationsPlaylistMusic serves a playlist of arbitrary tracks, paged by
// pageSize, with shelf-style continuations.
type integrationsPlaylistMusic struct {
	tracks      []youtube.MusicItem
	suggestions []youtube.MusicItem
	pageSize    int
}

func (m integrationsPlaylistMusic) RoundTrip(request *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(request.Body)
	asked := string(body)
	request.Body = io.NopCloser(strings.NewReader(asked))
	token := ""
	if _, rest, ok := strings.Cut(asked, `"continuation":"`); ok {
		token, _, _ = strings.Cut(rest, `"`)
	}
	render := func(list []youtube.MusicItem) string {
		var out []string
		for _, item := range list {
			runs := fmt.Sprintf(`{"text":%q}`, item.Subtitle)
			if item.Duration != "" {
				runs = fmt.Sprintf(`{"text":%q},{"text":" • "},{"text":%q}`, item.Subtitle, item.Duration)
			}
			out = append(out, fmt.Sprintf(`{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":%q,"playlistSetVideoId":%q},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":%q}]}}},{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[%s]}}}]}}`, item.VideoID, item.PlaylistSetID, item.Title, runs))
		}
		return strings.Join(out, ",")
	}
	page := func(from int) (string, string) {
		from = min(from, len(m.tracks)) // songs can go after the token was sent
		end := min(from+m.pageSize, len(m.tracks))
		next := ""
		if end < len(m.tracks) {
			next = "rapid-" + strconv.Itoa(end)
		}
		return render(m.tracks[from:end]), next
	}
	nextData := func(next string) string {
		if next == "" {
			return ""
		}
		return fmt.Sprintf(`,"continuations":[{"nextContinuationData":{"continuation":%q}}]`, next)
	}
	sugg := ""
	if len(m.suggestions) > 0 {
		sugg = `,"continuations":[{"nextContinuationData":{"continuation":"rapid-suggest"}}]`
	}
	header := `"header":{"musicResponsiveHeaderRenderer":{"title":{"runs":[{"text":"Rapid playlist"}]}}}`
	var reply string
	switch {
	case strings.Contains(asked, "VLPL_rapid"):
		items, next := page(0)
		reply = `{` + header + `,"contents":{"musicPlaylistShelfRenderer":{"contents":[` + items + `]` + nextData(next) + `}}` + sugg + `}`
	case token == "rapid-suggest":
		reply = `{"contents":{"musicShelfRenderer":{"contents":[` + render(m.suggestions) + `]}}}`
	case strings.HasPrefix(token, "rapid-"):
		from, _ := strconv.Atoi(strings.TrimPrefix(token, "rapid-"))
		items, next := page(from)
		kind := "musicPlaylistShelfContinuation"
		if from/m.pageSize%2 == 1 {
			kind = "playlistVideoListContinuation"
		}
		reply = `{"contents":{"` + kind + `":{"contents":[` + items + `]` + nextData(next) + `}}}`
	default:
		return fakeMusic{}.RoundTrip(request)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(reply)), Request: request}, nil
}

func TestDiscordPresence(tb *testing.T) {
	tear.Check(tb, func(t *tear.T) {
		item := youtube.MusicItem{
			VideoID: tear.StringN(1, 8, 8).Draw(t, "id"), Title: tear.StringN(1, 10, 10).Draw(t, "title"), Subtitle: tear.StringN(0, 12, 12).Draw(t, "subtitle"),
			Artist: tear.SampledFrom([]string{"", "Artist", "Solo"}).Draw(t, "artist"), Artists: tear.SampledFrom([]string{"", "Artist, Guest", "A & B"}).Draw(t, "artists"),
			Thumbnail: tear.SampledFrom([]string{"", "https://img.test/cover.jpg"}).Draw(t, "thumb"), Kind: tear.SampledFrom([]youtube.ItemKind{youtube.KindTrack, youtube.KindEpisode}).Draw(t, "kind"),
		}
		pos := time.Duration(tear.IntRange(0, 3600).Draw(t, "pos")) * time.Second
		dur := time.Duration(tear.IntRange(1, 5000).Draw(t, "dur")) * time.Second
		seek := uint64(tear.IntRange(0, 100).Draw(t, "seek"))
		got := discordPresenceState(item, pos, dur, seek)
		wantArtist := item.Artists
		if wantArtist == "" {
			wantArtist = item.Artist
		}
		if wantArtist == "" && item.Kind != youtube.KindEpisode {
			wantArtist = item.Subtitle
		}
		if got.Artist != wantArtist || got.VideoID != item.VideoID || got.Title != item.Title ||
			got.ArtworkURL != item.Thumbnail || got.Position != pos || got.Duration != dur ||
			got.SeekVersion != seek || !got.Playing {
			t.Fatalf("discordPresenceState(%+v) = %+v, want artist %q and fields copied", item, got, wantArtist)
		}
	})
}

func TestMergeHistory(tb *testing.T) {
	loc := time.FixedZone("UTC+7", 7*60*60)
	now := time.Date(2026, 3, 10, 15, 0, 0, 0, loc)
	labels := []string{"Today", "Yesterday", "This week", "Last week", "Last month"}
	offsets := []int{0, -1, -4, -9, -20}
	tear.Check(tb, func(t *tear.T) {
		remote := make([]remoteShelf, 0, len(labels)+1)
		for s, label := range labels {
			shelf := remoteShelf{title: label}
			for j := range tear.IntRange(1, 3).Draw(t, label) {
				shelf.items = append(shelf.items, youtube.MusicItem{VideoID: fmt.Sprintf("remote-%d-%d", s, j), Title: "Remote"})
			}
			remote = append(remote, shelf)
		}
		unknown := remoteShelf{title: "Something new"}
		for j := range tear.IntRange(1, 3).Draw(t, "unknown") {
			unknown.items = append(unknown.items, youtube.MusicItem{VideoID: fmt.Sprintf("unknown-%d", j), Title: "Unknown"})
		}
		remote = append(remote, unknown)
		var local, old []history.Entry
		byShelf := make([][]history.Entry, len(labels))
		for i := range tear.IntRange(1, 6).Draw(t, "local") {
			s := tear.IntRange(0, len(labels)-1).Draw(t, "shelf")
			at := now.AddDate(0, 0, offsets[s]).Add(-time.Duration(i*7+tear.IntRange(0, 5).Draw(t, "minute")) * time.Minute)
			entry := history.Entry{VideoID: fmt.Sprintf("local-%d", i), Title: fmt.Sprintf("Local %d", i), PlayedAt: at}
			local, byShelf[s] = append(local, entry), append(byShelf[s], entry)
			if i == 0 {
				remote[s].items = append(remote[s].items, youtube.MusicItem{VideoID: entry.VideoID, Title: "Remote Duplicate"})
			}
		}
		oldDay := now.AddDate(0, 0, -40)
		oldEntry := history.Entry{VideoID: "local-old", Title: "Local Old", PlayedAt: oldDay}
		local, old = append(local, oldEntry), []history.Entry{oldEntry}
		var wantTitles []string
		var wantIDs [][]string
		add := func(title string, local []history.Entry, remote []youtube.MusicItem) {
			entries := slices.Clone(local)
			slices.SortStableFunc(entries, func(a, b history.Entry) int { return b.PlayedAt.Compare(a.PlayedAt) })
			seen := map[string]bool{}
			appendUnique := func(id string) {
				if !seen[id] {
					seen[id], wantIDs[len(wantIDs)-1] = true, append(wantIDs[len(wantIDs)-1], id)
				}
			}
			wantTitles, wantIDs = append(wantTitles, title), append(wantIDs, nil)
			for _, e := range entries {
				appendUnique(e.VideoID)
			}
			for _, item := range remote {
				appendUnique(item.VideoID)
			}
		}
		for s, label := range labels {
			add(label, byShelf[s], remote[s].items)
		}
		add(unknown.title, nil, unknown.items)
		add(oldDay.Format("Monday, 2 January"), old, nil)
		sections := mergeHistory(local, remote, now)
		if len(sections) != len(wantTitles) {
			t.Fatalf("sections = %d, want %q", len(sections), wantTitles)
		}
		for i, section := range sections {
			if section.Title != wantTitles[i] || !slices.Equal(ids(section.Items), wantIDs[i]) {
				t.Fatalf("section %d = %q %v, want %q %v", i, section.Title, ids(section.Items), wantTitles[i], wantIDs[i])
			}
		}
	})
}

// A shelf takes the plays of its days, also where summer time starts at
// midnight, so that a day has no such hour.
func TestHistoryShelvesTakeTheirDaysWhenClocksChange(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		zone := tear.SampledFrom([]string{"America/Havana", "America/Santiago", "Asia/Beirut", "Africa/Cairo", "America/Asuncion"}).Draw(t, "zone")
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Skip(err)
		}
		// The clocks change in these weeks of spring, north and south.
		first := tear.SampledFrom([]time.Time{time.Date(2017, 9, 25, 12, 0, 0, 0, loc), time.Date(2025, 3, 1, 12, 0, 0, 0, loc), time.Date(2025, 4, 18, 12, 0, 0, 0, loc), time.Date(2025, 9, 1, 12, 0, 0, 0, loc)}).Draw(t, "first")
		now := first.AddDate(0, 0, tear.IntRange(0, 45).Draw(t, "day"))
		ago := tear.IntRange(0, 13).Draw(t, "ago")
		label := "Last week"
		switch {
		case ago == 0:
			label = "Today"
		case ago == 1:
			label = "Yesterday"
		case ago <= 6:
			label = "This week"
		}
		played := now.AddDate(0, 0, -ago)
		got := mergeHistory([]history.Entry{{VideoID: "local", PlayedAt: played}}, []remoteShelf{{title: label, items: tracks("remote")}}, now)
		if len(got) != 1 || len(got[0].Items) != 2 {
			t.Fatalf("in %s on %v, the play of %v is not in %q: %+v", zone, now, played, label, got)
		}
	})
}

func TestHistoryBucket(tb *testing.T) {
	loc := time.FixedZone("UTC+7", 7*60*60)
	months := []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
	tear.Check(tb, func(t *tear.T) {
		now := time.Date(2024+tear.IntRange(0, 2).Draw(t, "year"), time.Month(tear.IntRange(1, 12).Draw(t, "month")),
			tear.IntRange(1, 28).Draw(t, "day"), tear.IntRange(0, 23).Draw(t, "hour"), 0, 0, 0, loc)
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		type span struct {
			start, end time.Time
			ok         bool
		}
		monthsAgo := func(day time.Time) int { return (now.Year()-day.Year())*12 + int(now.Month()) - int(day.Month()) }
		// covers says whether the shelf holds the day that many days ago. Today
		// and yesterday have shelves of their own.
		relative := []struct {
			label  string
			covers func(day time.Time, ago int) bool
		}{
			{"today", func(_ time.Time, ago int) bool { return ago == 0 }},
			{"yesterday", func(_ time.Time, ago int) bool { return ago == 1 }},
			{"this week", func(_ time.Time, ago int) bool { return ago >= 2 && ago <= 6 }},
			{"last week", func(_ time.Time, ago int) bool { return ago >= 7 && ago <= 13 }},
			{"this month", func(day time.Time, ago int) bool { return ago >= 2 && monthsAgo(day) == 0 }},
			{"last month", func(day time.Time, _ int) bool { return monthsAgo(day) == 1 }},
			{"this year", func(day time.Time, ago int) bool { return ago >= 2 && day.Year() == now.Year() }},
			{"last year", func(day time.Time, _ int) bool { return day.Year() == now.Year()-1 }},
		}
		for _, shelf := range relative {
			var want span
			for ago := range 2 * 366 {
				if day := today.AddDate(0, 0, -ago); shelf.covers(day, ago) {
					if !want.ok {
						want.end = day
					}
					want.start, want.ok = day, true
				}
			}
			start, end, ok := historyBucket(shelf.label, now)
			if ok != want.ok || ok && (!start.Equal(want.start) || !end.Equal(want.end)) {
				t.Fatalf("historyBucket(%q, %v) = %v, %v, %v; want %+v", shelf.label, now, start, end, ok, want)
			}
			if upper, _, upperOK := historyBucket(" "+strings.ToUpper(shelf.label), now); upperOK != ok || !upper.Equal(start) {
				t.Fatalf("historyBucket(%q, %v) depends on the case or padding of the label", shelf.label, now)
			}
		}
		var label string
		var want span
		switch tear.IntRange(0, 1).Draw(t, "kind") {
		case 0:
			mi := tear.IntRange(0, 11).Draw(t, "month")
			year := 2023 + tear.IntRange(0, 4).Draw(t, "year")
			y := year
			label = fmt.Sprintf("%s %d", months[mi], year)
			switch tear.IntRange(0, 2).Draw(t, "format") {
			case 1:
				label = fmt.Sprintf("%s %d", months[mi][:3], year)
			case 2:
				label = months[mi]
				y = now.Year()
				if time.Month(mi+1) > now.Month() {
					y--
				}
			}
			want.start = time.Date(y, time.Month(mi+1), 1, 0, 0, 0, 0, loc)
			want.end, want.ok = want.start.AddDate(0, 1, -1), true
		default:
			label = tear.StringMatching(`[0-9!?#@ ]{0,10}`).Draw(t, "garbage")
		}
		gotStart, gotEnd, gotOK := historyBucket(label, now)
		if gotOK != want.ok || !gotStart.Equal(want.start) || !gotEnd.Equal(want.end) {
			t.Fatalf("historyBucket(%q, %v) = %v, %v, %v; want %+v", label, now, gotStart, gotEnd, gotOK, want)
		}
	})
}

func TestSettingsSearch(tb *testing.T) {
	var cards []settingsRow
	for _, row := range settingsRows {
		if row.card != nil {
			cards = append(cards, row)
		}
	}
	tear.Check(tb, func(t *tear.T) {
		row := cards[tear.IntRange(0, len(cards)-1).Draw(t, "row")]
		part := row.search[tear.IntRange(0, len(row.search)-1).Draw(t, "start"):]
		query := part[:tear.IntRange(1, min(6, len(part))).Draw(t, "size")]
		if tear.Bool().Draw(t, "upper") {
			query = strings.ToUpper(query)
		}
		if tear.Bool().Draw(t, "pad") {
			query = " \t" + query + " "
		}
		if tear.Bool().Draw(t, "garbage") {
			query = tear.OneOf(tear.StringMatching(`[0-9]{1,6}`), tear.SampledFrom([]string{"", "   "})).Draw(t, "query")
		}
		needle := strings.ToLower(strings.TrimSpace(query))
		var want []string
		for start := 0; start < len(settingsRows); {
			end := start + 1
			for end < len(settingsRows) && settingsRows[end].heading == "" {
				end++
			}
			section := strings.Contains(strings.ToLower(settingsRows[start].heading), needle)
			var keys []string
			for _, r := range settingsRows[start+1 : end] {
				if section || strings.Contains(r.search, needle) {
					keys = append(keys, r.key)
				}
			}
			if len(keys) > 0 {
				want = append(append(want, settingsRows[start].key), keys...)
			}
			start = end
		}
		filtered := settingsRowsFor(query)
		got := make([]string, len(filtered))
		for i, row := range filtered {
			got[i] = row.key
		}
		if !slices.Equal(got, want) {
			t.Fatalf("settingsRowsFor(%q) = %v, want %v", query, got, want)
		}
	})
}

func (r *rootUITrialTB) openPlaylist(m integrationsPlaylistMusic) (*app, *ui.Tester) {
	a, _ := playbackApp(r)
	a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: m}})
	a.router.Push("/playlist/VLPL_rapid")
	tt := newTester(r, a.view, 1000, 800)
	tt.Frame()
	return a, tt
}

func TestEveryPageDraws(tb *testing.T) {
	resetFakes()
	tb.Cleanup(clearM3)
	pages := []struct{ path, want string }{
		{"/library", "Your library lives here"},
		{"/search", "Find your next favourite"},
		{"/nowhere", "That page does not exist."},
		{"/home", "Deep Focus"},
		{"/explore", "Night Drive"},
		{"/settings", "Sign in"},
		{"/album/MPREb_test", "Album Track One"},
		{"/playlist/VLPL_songs", "Ameiro"},
	}
	a := newTestApp(tb)
	tt := newTester(tb, a.view, 1000, 700)
	tear.Check(tb, func(t *tear.T) {
		page := pages[tear.IntRange(0, len(pages)-1).Draw(t, "page")]
		width := float32(tear.IntRange(720, 1600).Draw(t, "width"))
		height := float32(tear.IntRange(480, 1200).Draw(t, "height"))
		a.router.Push(page.path)
		tt.Resize(width, height)
		tt.Frame()
		if !tt.HasText(page.want) {
			t.Fatalf("%s at %vx%v did not show %q: %q", page.path, width, height, page.want, tt.Texts())
		}
	})
}

func TestHomeSongColumns(tb *testing.T) {
	resetFakes()
	tb.Cleanup(clearM3)
	a := newTestApp(tb)
	a.router.Push("/home")
	tt := newTester(tb, a.view, 1200, 800)
	tt.Frame()
	tear.Check(tb, func(t *tear.T) {
		n := tear.IntRange(4, 12).Draw(t, "songs")
		songs := make([]youtube.MusicItem, n)
		for i := range songs {
			songs[i] = youtube.MusicItem{Kind: youtube.KindTrack, VideoID: fmt.Sprintf("top-%d", i), Title: fmt.Sprintf("Top %d", i+1), Artist: "Someone"}
		}
		feed := &a.page.Peek().feed
		feed.sections = []youtube.MusicSection{{Title: "Trending songs for you", Items: songs}}
		feed.shaped = false
		a.page.Peek().changed()
		a.refresh()
		tt.Frame()
		u := integrationUI{t, tt}
		prevX := float32(-100)
		for g := range (n + 3) / 4 {
			first := g * 4
			columnX := u.find(fmt.Sprintf("Top %d", first+1)).X
			u.must(g == 0 || columnX > prevX+50, "column %d starts at x=%.0f, not after %.0f", g, columnX, prevX)
			for j := first + 1; j < min(first+4, n); j++ {
				u.must(u.find(fmt.Sprintf("Top %d", j+1)).X == columnX, "song %d is not in column x=%.0f", j+1, columnX)
			}
			prevX = columnX
		}
		u.click("Play all")
		tt.Frame()
		queued := ids(a.queue.items())
		u.must(a.queue.source() == "Trending songs for you" && len(queued) >= n && slices.Equal(queued[:n], ids(songs)), "Play all queued %v from %q, want the %d songs in order", queued, a.queue.source(), n)
	})
}

func TestHomeSpeedDialGrid(tb *testing.T) {
	tear.Check(tb, func(t *tear.T) {
		resetFakes()
		tb.Cleanup(clearM3)
		n := tear.IntRange(4, 10).Draw(t, "dial tiles")
		dial := make([]youtube.MusicItem, n)
		var dialSongs []string
		for i := range dial {
			title := fmt.Sprintf("Dial %d", i+1)
			switch tear.SampledFrom([]string{"track", "video", "playlist", "artist"}).Draw(t, "kind") {
			case "track":
				id := fmt.Sprintf("sd-track-%d", i)
				dial[i] = youtube.MusicItem{Kind: youtube.KindTrack, ID: id, VideoID: id, Title: title}
				dialSongs = append(dialSongs, id)
			case "video":
				id := fmt.Sprintf("sd-vid-%d", i)
				dial[i] = youtube.MusicItem{Kind: youtube.KindVideo, ID: id, VideoID: id, Title: title}
				dialSongs = append(dialSongs, id)
			case "playlist":
				id := fmt.Sprintf("VLPLsd_%d", i)
				dial[i] = youtube.MusicItem{Kind: youtube.KindPlaylist, ID: id, BrowseID: id, Title: title}
			case "artist":
				id := fmt.Sprintf("UCsd_%d", i)
				dial[i] = youtube.MusicItem{Kind: youtube.KindArtist, ID: id, BrowseID: id, Title: title}
			}
		}
		picks := make([]youtube.MusicItem, 4)
		for i := range picks {
			picks[i] = youtube.MusicItem{Kind: youtube.KindTrack, VideoID: fmt.Sprintf("qp-%d", i), Title: fmt.Sprintf("Pick %d", i+1), Artist: "Someone"}
		}
		a := newTestApp(tb)
		a.router.Push("/home")
		tt := newTester(tb, a.view, 1200, 800)
		tt.Frame()
		feed := &a.page.Peek().feed
		feed.sections = []youtube.MusicSection{
			{Title: "Speed dial", Kind: youtube.SpeedDialKind, Items: dial},
			{Title: "Song mixes", Items: picks},
		}
		feed.shaped = false
		a.page.Peek().changed()
		a.refresh()
		tt.Frame()
		u := integrationUI{t, tt}
		// Speed dial arranges square squircle tiles in scrollable columns of speedDialRows.
		prevX := float32(-100)
		for g := range (n + speedDialRows - 1) / speedDialRows {
			first := g * speedDialRows
			firstBox := u.find(fmt.Sprintf("Dial %d", first+1))
			u.must(firstBox.W == firstBox.H, "speed dial tile %d is %.0fx%.0f, want square", first+1, firstBox.W, firstBox.H)
			u.must(g == 0 || firstBox.X > prevX+100, "speed dial column %d starts at x=%.0f, not after %.0f", g, firstBox.X, prevX)
			prevY := firstBox.Y
			for j := first + 1; j < min(first+speedDialRows, n); j++ {
				box := u.find(fmt.Sprintf("Dial %d", j+1))
				u.must(box.W == box.H && box.X == firstBox.X && box.Y > prevY+100, "speed dial tile %d at (%.0f, %.0f) %.0fx%.0f, want square at x=%.0f below y=%.0f", j+1, box.X, box.Y, box.W, box.H, firstBox.X, prevY)
				prevY = box.Y
			}
			prevX = firstBox.X
		}
		// Quick picks right after Speed dial keeps its song columns and Play all.
		u.must(tt.HasExactText("Play all"), "Play all missing for Song mixes after Speed dial: %v", tt.Texts())
		u.click("Play all")
		tt.Frame()
		queued := ids(a.queue.items())
		u.must(a.queue.source() == "Song mixes" && len(queued) >= len(picks) && slices.Equal(queued[:len(picks)], ids(picks)), "Play all queued %v from %q, want %v", queued, a.queue.source(), ids(picks))
		// Clicking a playable Speed dial tile queues the shelf's songs in order.
		if len(dialSongs) > 0 {
			for i, item := range dial {
				if item.IsTrack() {
					u.click(fmt.Sprintf("Dial %d", i+1))
					tt.Frame()
					got := ids(a.queue.items())
					u.must(a.queue.source() == "Home" && len(got) >= len(dialSongs) && slices.Equal(got[:len(dialSongs)], dialSongs), "clicking %s queued %v from %q, want %v", item.Title, got, a.queue.source(), dialSongs)
					break
				}
			}
		}
	})
}

func TestPlaylistSorting(tb *testing.T) {
	fields := []playlistSortField{playlistSortOriginal, playlistSortTitle, playlistSortArtist, playlistSortDuration}
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		n := tear.IntRange(1, 8).Draw(t, "tracks")
		tracks := make([]youtube.MusicItem, n)
		artists := map[string]string{}
		seconds := map[string]int{}
		for i := range tracks {
			title := tear.SampledFrom([]string{"Alpha", "alpha", "Bravo", "Charlie", "Delta"}).Draw(t, "title")
			artist := tear.SampledFrom([]string{"Ada", "ada", "Bo", "Cy"}).Draw(t, "artist")
			sec := tear.IntRange(1, 4).Draw(t, "minute")*60 + tear.IntRange(0, 3).Draw(t, "quarter")*15
			tracks[i] = youtube.MusicItem{VideoID: fmt.Sprintf("rapid-%d", i), Title: title, Subtitle: artist, Duration: fmt.Sprintf("%d:%02d", sec/60, sec%60)}
			artists[tracks[i].VideoID], seconds[tracks[i].VideoID] = artist, sec
		}
		actions := tear.SliceOfN(tear.IntRange(0, 4), 1, 4).Draw(t, "actions")
		a, tt := r.openPlaylist(integrationsPlaylistMusic{tracks: tracks, pageSize: n})
		u := integrationUI{t, tt}
		u.click("Sort: Original order")
		tt.Frame()
		u.must(a.detailSortOpen, "the sort control did not open its menu")
		control := u.find("Sort: Original order")
		tt.ClickAt(ui.Point{X: control.X + control.W/2, Y: control.Y + control.H/2})
		tt.Frame()
		u.must(!a.detailSortOpen && !tt.HasText("Artist"), "the sort menu did not close: %q", tt.Texts())
		state := playlistSort{}
		want := func() []string {
			out := slices.Clone(tracks)
			if state.field == playlistSortOriginal {
				if state.desc {
					slices.Reverse(out)
				}
				return ids(out)
			}
			slices.SortStableFunc(out, func(x, y youtube.MusicItem) int {
				key := func(item youtube.MusicItem) (string, int, string) {
					var primary string
					sec := 0
					switch state.field {
					case playlistSortArtist:
						primary = strings.ToLower(artists[item.VideoID])
					case playlistSortDuration:
						sec = seconds[item.VideoID]
					case playlistSortOriginal, playlistSortTitle:
					}
					return primary, sec, strings.ToLower(item.Title)
				}
				xp, xs, xt := key(x)
				yp, ys, yt := key(y)
				c := cmp.Or(cmp.Compare(xp, yp), cmp.Compare(xs, ys), cmp.Compare(xt, yt))
				if state.desc {
					return -c
				}
				return c
			})
			return ids(out)
		}
		for _, action := range actions {
			if action == len(fields) {
				label := "Sort descending"
				if state.desc {
					label = "Sort ascending"
				}
				u.click(label)
				state.desc = !state.desc
			} else {
				u.click("Sort: " + state.label())
				tt.Frame()
				u.click(playlistSort{field: fields[action]}.label())
				state.field = fields[action]
			}
			tt.Frame()
			dir := "Sort ascending"
			if !state.desc {
				dir = "Sort descending"
			}
			u.must(a.detailSort == state && tt.HasText("Sort: "+state.label()) && tt.HasText(dir), "control = %v, want %v; %q", a.detailSort, state, tt.Texts())
			u.must(slices.Equal(ids(a.page.Peek().playable), want()), "playable = %v, want %v for %v", ids(a.page.Peek().playable), want(), state)
		}
	})
}

func TestPlaylistSearch(tb *testing.T) {
	words := []string{"Ameiro", "Nova", "Meteorite", "Kaori"}
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		n := tear.IntRange(1, 7).Draw(t, "tracks")
		tracks := make([]youtube.MusicItem, n)
		titleWords, artists, allTitles := make([]string, n), make([]string, n), make([]string, n)
		for i := range tracks {
			titleWords[i] = tear.SampledFrom(words).Draw(t, "word")
			artists[i] = tear.SampledFrom([]string{"Nova", "Kaori", "Ada"}).Draw(t, "artist")
			allTitles[i] = fmt.Sprintf("Track %d %s", i, titleWords[i])
			tracks[i] = youtube.MusicItem{VideoID: fmt.Sprintf("rapid-%d", i), Title: allTitles[i], Subtitle: artists[i], Duration: "3:00"}
		}
		query := "zzz no match"
		switch tear.IntRange(0, 2).Draw(t, "query kind") {
		case 0:
			query = titleWords[tear.IntRange(0, n-1).Draw(t, "word")]
		case 1:
			query = artists[tear.IntRange(0, n-1).Draw(t, "artist")]
		}
		if tear.Bool().Draw(t, "upper") {
			query = strings.ToUpper(query)
		}
		if tear.Bool().Draw(t, "pad") {
			query = "  " + query + " "
		}
		needle := strings.ToLower(strings.TrimSpace(query))
		var matched []int
		for i := range tracks {
			if strings.Contains(strings.ToLower(tracks[i].Title), needle) || strings.Contains(strings.ToLower(artists[i]), needle) {
				matched = append(matched, i)
			}
		}
		a, tt := r.openPlaylist(integrationsPlaylistMusic{tracks: tracks, pageSize: n})
		u := integrationUI{t, tt}
		rowTitles := func() []string {
			var out []string
			for _, row := range a.page.Peek().rows {
				if row.kind == rowTrack && row.queue == nil {
					out = append(out, row.title)
				}
			}
			return out
		}
		u.must(!a.detailSearchOpen && slices.Equal(ids(a.page.Peek().playable), ids(tracks)), "search open %v or playable = %v", a.detailSearchOpen, ids(a.page.Peek().playable))
		sortControl, searchButton := u.find("Sort: Original order"), u.find("Search in this playlist")
		u.must(searchButton.Y < sortControl.Y+sortControl.H && searchButton.Y+searchButton.H > sortControl.Y, "search button %v is not on the Sort row %v", searchButton, sortControl)
		u.click("Search in this playlist")
		tt.Frame()
		bar := u.find("Search in this playlist")
		sortControl = u.find("Sort: Original order")
		u.must(bar.Y < sortControl.Y+sortControl.H && bar.Y+bar.H > sortControl.Y, "the search bar %v is not on the Sort row %v", bar, sortControl)
		tt.Type(query)
		u.frames(2)
		var want []string
		for _, i := range matched {
			want = append(want, tracks[i].Title)
		}
		u.must(slices.Equal(rowTitles(), want), "search %q shows %q, want %q", query, rowTitles(), want)
		u.must(slices.Equal(ids(a.page.Peek().playable), ids(tracks)), "filtering changed playable to %v", ids(a.page.Peek().playable))
		if len(matched) > 0 {
			u.click(tracks[matched[0]].Title)
			u.frames(2)
			u.must(slices.Equal(ids(a.queue.items()), ids(tracks)), "playing a match queued %v, want the whole playlist", ids(a.queue.items()))
			u.must(a.queue.index() == matched[0] && a.current.Peek().VideoID == tracks[matched[0]].VideoID, "played %q at %d, want %q at %d", a.current.Peek().VideoID, a.queue.index(), tracks[matched[0]].VideoID, matched[0])
		} else {
			u.must(slices.ContainsFunc(a.page.Peek().rows, func(row row) bool {
				return row.kind == rowEmpty && strings.Contains(row.title, strings.TrimSpace(query))
			}), "no empty state for %q: %#v", query, a.page.Peek().rows)
		}
		u.click("Close the search")
		u.frames(3)
		u.must(!a.detailSearchOpen && a.detailFilter == "" && slices.Equal(rowTitles(), allTitles), "closing left search open %v on %q with %q", a.detailSearchOpen, a.detailFilter, rowTitles())
		u.find("Search in this playlist")
	})
}

func TestPlaylistSuggestions(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		total, count := tear.IntRange(1, 4).Draw(t, "tracks"), tear.IntRange(1, 12).Draw(t, "suggestions")
		tracks, suggestions := make([]youtube.MusicItem, total), make([]youtube.MusicItem, count)
		for i := range tracks {
			tracks[i] = youtube.MusicItem{VideoID: fmt.Sprintf("rapid-%d", i), Title: fmt.Sprintf("Track %d", i), Subtitle: "Someone"}
		}
		for i := range suggestions {
			suggestions[i] = youtube.MusicItem{VideoID: fmt.Sprintf("pick-%d", i), Title: fmt.Sprintf("Pick %d", i), Subtitle: "Someone"}
		}
		a, _ := playbackApp(r)
		a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: integrationsPlaylistMusic{
			tracks: tracks, suggestions: suggestions, pageSize: total,
		}}})
		a.router.Push("/playlist/VLPL_rapid")
		tt := newTester(r, a.view, 1000, 1800)
		for i := 0; i < 30 && len(a.page.Peek().feed.similar) < count; i++ {
			tt.Frame()
		}
		tt.Frame()
		u := integrationUI{t, tt}
		shown := min(suggestionsShown, count)
		u.must(tt.HasText("Similar songs") && len(a.page.Peek().feed.similar) == count && a.page.Peek().feed.similarShown == shown,
			"similar = %d shown %d, want %d shown %d: %q", len(a.page.Peek().feed.similar), a.page.Peek().feed.similarShown, count, shown, tt.Texts())
		u.text(suggestions[0].Title)
		u.text(suggestions[shown-1].Title)
		if count > shown {
			u.noText(suggestions[shown].Title)
		}
		u.must(slices.Equal(ids(a.page.Peek().playable), ids(tracks)), "playable holds %v, want only %v", ids(a.page.Peek().playable), ids(tracks))
		u.click(suggestions[0].Title)
		tt.Frame()
		u.must(a.current.Peek().VideoID == suggestions[0].VideoID, "playing suggestion left %q current", a.current.Peek().VideoID)
		u.must(!slices.ContainsFunc(a.queue.items(), func(item youtube.MusicItem) bool { return slices.Contains(ids(tracks), item.VideoID) }), "the suggestion queue holds playlist songs: %v", ids(a.queue.items()))
		if count > suggestionsShown {
			u.click("Show more")
			tt.Frame()
			u.must(a.page.Peek().feed.similarShown == min(suggestionsShown*2, count), "after Show more similarShown = %d, want %d", a.page.Peek().feed.similarShown, min(suggestionsShown*2, count))
		}
	})
}

func TestPlaylistSuggestionsRetry(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		empty := tear.Bool().Draw(t, "empty response instead of HTTP error")
		title := fmt.Sprintf("New suggestion %d", tear.IntRange(1, 100).Draw(t, "suggestion"))
		first := integrationsPlaylistMusic{
			tracks:      []youtube.MusicItem{{VideoID: "track", Title: "Playlist track"}},
			suggestions: []youtube.MusicItem{{VideoID: "first", Title: "Original suggestion"}},
			pageSize:    1,
		}
		next := integrationsPlaylistMusic{
			suggestions: []youtube.MusicItem{{VideoID: "next", Title: title}},
		}
		a := newTestApp(r)
		requests := 0
		a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(request.Body)
			if err != nil {
				return nil, err
			}
			asked := string(body)
			request.Body = io.NopCloser(strings.NewReader(asked))
			if !strings.Contains(asked, `"continuation":"rapid-suggest"`) {
				return first.RoundTrip(request)
			}
			requests++
			switch requests {
			case 1:
				response, err := first.RoundTrip(request)
				if err != nil {
					return nil, err
				}
				payload, err := io.ReadAll(response.Body)
				response.Body.Close()
				if err != nil {
					return nil, err
				}
				reply := strings.Replace(string(payload), `{"contents":`, `{"continuations":[{"nextContinuationData":{"continuation":"rapid-suggest"}}],"contents":`, 1)
				response.Body = io.NopCloser(strings.NewReader(reply))
				return response, nil
			case 2:
				status := http.StatusBadRequest
				if empty {
					status = http.StatusOK
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: request}, nil
			default:
				return next.RoundTrip(request)
			}
		})}})
		a.router.Push("/playlist/VLPL_rapid")
		tt := newTester(r, a.view, 1000, 1000)
		u := integrationUI{t, tt}
		tt.Frame()
		u.text("Original suggestion")
		u.click("Show more")
		tt.Frame()
		const retry = "Could not load more. Try again"
		u.text("Original suggestion")
		u.text(retry)
		u.noText("Show more")
		u.must(requests == 2, "showing another page made %d requests including the first page, want 2", requests)
		u.click(retry)
		tt.Frame()
		u.must(requests == 3, "retry made no request for the failed page, requests = %d, want 3", requests)
		u.text(title)
		u.noText(retry)
		u.text("Playlist track")
	})
}

func TestPlaylistPages(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		total, count := tear.IntRange(1, 90).Draw(t, "tracks"), tear.IntRange(0, 8).Draw(t, "suggestions")
		tracks, suggestions := make([]youtube.MusicItem, total), make([]youtube.MusicItem, count)
		for i := range tracks {
			tracks[i] = youtube.MusicItem{VideoID: fmt.Sprintf("rapid-track-%d", i), Title: fmt.Sprintf("Rapid Track %d", i), Subtitle: "Someone"}
		}
		for i := range suggestions {
			suggestions[i] = youtube.MusicItem{VideoID: fmt.Sprintf("rapid-pick-%d", i), Title: fmt.Sprintf("Rapid Pick %d", i), Subtitle: "Someone"}
		}
		a, _ := r.openPlaylist(integrationsPlaylistMusic{
			tracks: tracks, suggestions: suggestions,
			pageSize: tear.IntRange(1, 25).Draw(t, "page size"),
		})
		r.must(slices.Equal(ids(a.page.Peek().playable), ids(tracks)) && len(a.page.Peek().feed.similar) == count,
			"playable = %d items, similar = %d, want %d and %d", len(a.page.Peek().playable), len(a.page.Peek().feed.similar), total, count)
	})
}

func TestPlaylistDownloads(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		total := tear.IntRange(1, 80).Draw(t, "tracks")
		tracks := make([]youtube.MusicItem, total)
		for i := range tracks {
			tracks[i] = youtube.MusicItem{VideoID: fmt.Sprintf("rapid-track-%d", i), Title: fmt.Sprintf("Rapid Track %d", i), Subtitle: "Someone"}
		}
		a := newTestApp(r)
		a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: integrationsPlaylistMusic{
			tracks: tracks, pageSize: tear.IntRange(1, 20).Draw(t, "page size"),
		}}})
		got, token := []youtube.MusicItem(nil), ""
		a.withCollectionTracks(youtube.MusicItem{PlaylistID: "PL_rapid", Title: "Rapid"}, "rapid-download", true, func(items []youtube.MusicItem, rest string) {
			got, token = items, rest
		})
		r.must(token == "" && slices.Equal(ids(got), ids(tracks)), "download has %d songs (token %q), want %d in order", len(got), token, total)
	})
}

func TestPlayingBeforePlaylistLoads(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		resetFakes()
		a, _ := playbackApp(r)
		var pending []func()
		heldPage, heldQueue := false, false
		a.run = func(work func()) {
			if a.pageSimilar.busy() && !heldPage {
				heldPage = true
				pending = append(pending, work)
				return
			}
			if a.queueRest.busy() && !heldQueue {
				heldQueue = true
				pending = append(pending, work)
				return
			}
			work()
		}
		id := tear.SampledFrom([]string{"VLPL_paginated", "VLPL_page_token"}).Draw(t, "playlist")
		replace := tear.Bool().Draw(t, "replace")
		pickNext := tear.Bool().Draw(t, "pick next")
		a.router.Push("/playlist/" + id)
		tt := newTester(r, a.view, 1000, 700)
		tt.Frame()
		r.must(len(a.page.Peek().playable) == 100, "first page holds %d songs, want 100", len(a.page.Peek().playable))
		r.must(tt.Click("Play") == nil, "no Play button: %q", tt.Texts())
		tt.Frame()
		r.must(a.queue.len() == 100 && a.current.Peek().VideoID == "track-0", "early playback: current=%q queue=%d", a.current.Peek().VideoID, a.queue.len())
		if pickNext {
			r.must(tt.Click("Up next") == nil && tt.Click("Track 1") == nil, "could not pick Track 1 from Up next")
			tt.Frame()
		}
		a.router.Push("/album/MPREb_test")
		tt.Frame()
		if replace {
			r.must(tt.Click("Album Track One") == nil, "album track missing: %q", tt.Texts())
			tt.Frame()
		}
		for _, work := range pending {
			work()
		}
		tt.Frame()
		if replace {
			r.must(a.queue.len() == 1 && a.current.Peek().VideoID == "vid-3", "old playlist changed replacement queue: %v", ids(a.queue.items()))
			return
		}
		wantCurrent, wantRemaining := "track-0", 145
		if pickNext {
			wantCurrent, wantRemaining = "track-1", 144
		}
		r.must(a.queue.len() == 146 && a.queue.remaining() == wantRemaining && a.current.Peek().VideoID == wantCurrent && a.queue.at(145).VideoID == "track-145",
			"completed playback: current=%q queue=%d remaining=%d final=%q, want %q %d track-145", a.current.Peek().VideoID, a.queue.len(), a.queue.remaining(), a.queue.at(145).VideoID, wantCurrent, wantRemaining)
	})
}

func TestSearchSuggestionChoices(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		resetFakes()
		searches.Store(0)
		start := tear.SampledFrom([]string{"/search", "/explore"}).Draw(t, "page")
		chooseSong := tear.Bool().Draw(t, "song")
		a := newTestApp(r)
		a.router.Push(start)
		tt := newTester(r, a.view, 1000, 700)
		tt.Frame()
		r.must(tt.Click(searchPlaceholder) == nil, "no global search: %q", tt.Texts())
		tt.Type("yor")
		answerSuggestions(r, a, tt)
		r.must(tt.HasText("Yorushika songs") && tt.HasText("16M monthly audience") && searches.Load() == 0, "suggestions are missing or typing ran a search: %q", tt.Texts())
		if chooseSong {
			r.must(tt.Click("Yorushika songs") == nil, "could not choose the song suggestion")
			answerSearch(r, a, tt)
			route, _ := a.route()
			r.must(route.id == routeSearch && a.search.query.Peek() == "Yorushika songs", "choosing a song suggestion left %q with query %q", a.path(), a.search.query.Peek())
			r.must(tt.HasText("Search Result Song") && searches.Load() == 1, "the search did not run: %q", tt.Texts())
			r.must(slices.Contains(a.settings.Recent, "Yorushika songs"), "the search was not remembered: %v", a.settings.Recent)
		} else {
			r.must(tt.Click("16M monthly audience") == nil, "could not choose the artist suggestion")
			tt.Frame()
			r.must(strings.HasPrefix(a.path(), "/artist/UCyorushika") && searches.Load() == 0, "choosing an artist opened %q after %d searches", a.path(), searches.Load())
		}
	})
}

func TestAlbumCoverLoadsFromPlayerMetadata(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a, r := tonesApp(t, 600)
		r.url = func(string, int) (string, error) { return r.file, nil }
		a.thumbs.Close()
		var art artFlag
		a.thumbs = artwork.New(&http.Client{Transport: redArt{}}, art.loaded)
		t.Cleanup(a.thumbs.Close)
		a.router.Push("/playlist/VLPL_album_cover")
		tt := newTester(t, a.view, 1440, 900)
		u := integrationUI{t, tt}
		u.click("Linked Track")
		pollUntil(t, a, "playing", a.player.Playing)
		tt.Frame()
		u.click("Go to album: After Hours")
		tt.Advance(time.Second)
		u.must(a.router.Path() == "/album/MPREb_nested" && a.page.Peek().detail.title == "After Hours" && a.page.Peek().detail.art == "https://img.test/album.png" && tt.HasText("Album Track One"),
			"album link lost its header or tracks: path %q, detail %+v, texts %q", a.router.Path(), a.page.Peek().detail, tt.Texts())
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			art.pump(a)
			tt.Frame()
			cover := u.find("More options for After Hours")
			p := tt.Image().RGBAAt(int(cover.X+cover.W/2), int(cover.Y+cover.H/2))
			if p.R > 180 && p.G < 30 && p.B < 30 {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("album artwork never replaced the placeholder")
	})
}

func TestSettingsSearchUI(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.router.Push("/home")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		tt.Frame()
		account := u.find("Account")
		u.find(searchPlaceholder)
		a.router.Push("/settings")
		u.frames(3)
		u.noFind(searchPlaceholder)
		u.must(!hasLink(u.tt, "Account") || u.find("Account") != account, "Settings shows the account in its top bar")
		u.find("Search settings")
		u.text("Sign in")
		u.click("Search settings")
		tt.Advance(300 * time.Millisecond)
		u.must(a.router.Path() == "/settings", "opening settings search navigated to %q", a.router.Path())
		u.find("Close the search")
		u.must(u.find("Search settings").W >= 300, "the expanded field is too narrow: %v", u.find("Search settings"))
		tt.Type("Discord")
		tt.Frame()
		u.text("Discord Rich Presence")
		u.noText("Normalize loudness")
		tt.Type(" unmatched")
		tt.Frame()
		u.text("No settings found")
		u.click("Clear search")
		tt.Frame()
		u.text("Sign in")
		u.noText("No settings found")
		u.must(a.settingsSearch.open.Peek(), "clearing the query closed Settings search")
		u.click("Close the search")
		tt.Advance(300 * time.Millisecond)
		u.must(!a.settingsSearch.open.Peek() && a.settingsSearch.query.Peek() == "", "closing left settings search open with query %q", a.settingsSearch.query.Peek())
		u.find("Search settings")
		a.router.Push("/stats")
		u.frames(3)
		u.noFind("Search settings")
		u.must(!hasLink(u.tt, "Account") || u.find("Account") != account, "Stats shows the account in its top bar")
		a.router.Push("/home")
		u.frames(3)
		u.find(searchPlaceholder)
		u.must(hasLink(u.tt, "Account") && u.find("Account") == account, "the home page account button moved")
	})
}

func TestHomeShowMoreAppendsContinuationSections(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		a := newTestApp(t)
		a.router.Push("/home")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		tt.Frame()
		a.page.Peek().feed.more = "home-more"
		a.page.Peek().changed()
		a.refresh()
		tt.Frame()
		u.click("Show more")
		u.must(homeMoreRequests.Load() == 1 && len(a.page.Peek().feed.sections) == 2, "continuation requests = %d, sections = %d", homeMoreRequests.Load(), len(a.page.Peek().feed.sections))
		if s := a.page.Peek().feed.sections[1]; s.Title != "More picks" || len(s.Items) != 1 || s.Items[0].Title != "More Ambient" {
			t.Errorf("continuation section = %+v", s)
		}
	})
}

func TestRightClickingASuggestionOffersItsMenu(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.router.Push("/search")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		searches.Store(0)
		u.click(searchPlaceholder)
		tt.Type("yor")
		answerSuggestions(t, a, tt)
		mustShow(t, tt, "Suggested Song", "16M monthly audience")
		u.rightClick("Suggested Song")
		tt.Frame()
		mustShow(t, tt, "Play next", "Add to queue", "Add to playlist", "Copy", "Suggested Song")
		a.menu.close()
		a.sync()
		tt.Frame()
		u.rightClick("16M monthly audience")
		tt.Frame()
		mustShow(t, tt, "Go to artist", "Copy link")
		u.click("Copy link")
		tt.Frame()
		u.must(tt.Clipboard() == "https://music.youtube.com/browse/UCyorushika", "Copy link copied %q", tt.Clipboard())
		u.must(!a.menu.open.Peek() && tt.HasText("16M monthly audience"), "the menu or panel closed wrongly: %q", tt.Texts())
		route, _ := a.route()
		u.must(searches.Load() == 0 && route.id == routeSearch && a.current.Peek().VideoID == "", "a right click searched %d, left for %v, played %q", searches.Load(), route.id, a.current.Peek().VideoID)
	})
}

func TestASongsMenuCopiesItsTitleAndArtist(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.router.Push("/playlist/VLPL_metadata")
		tt := newTester(t, a.view, 1180, 850)
		u := integrationUI{t, tt}
		tt.Frame()
		u.rightClick("Linked Track")
		tt.Frame()
		u.click("Copy")
		tt.Frame()
		mustShow(t, tt, "Copy title", "Copy artist")
		u.click("Copy title")
		tt.Frame()
		u.must(tt.Clipboard() == "Linked Track" && !a.menu.open.Peek(), "Copy title copied %q, menu open %v", tt.Clipboard(), a.menu.open.Peek())
		row := u.find("Linked Track")
		tt.MoveTo(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
		tt.Frame()
		u.click("More options for Linked Track")
		tt.Frame()
		u.click("Copy")
		tt.Frame()
		u.click("Copy artist")
		tt.Frame()
		u.must(tt.Clipboard() == "Aurora Vale, Guest Artist" && !a.menu.open.Peek(), "Copy artist copied %q, menu open %v", tt.Clipboard(), a.menu.open.Peek())
		u.rightClick("Unlinked Track")
		tt.Frame()
		u.click("Copy")
		tt.Frame()
		u.text("Copy title")
		u.noText("Copy artist")
		a.menu.close()
		a.sync()
	})
}

func TestChoosingASuggestedSongStartsItsRadio(t *testing.T) {
	for _, page := range []string{"/search", "/playlist/VLPL_songs"} {
		t.Run(page, func(t *testing.T) {
			tear.Check(t, func(t *tear.T) {
				resetFakes()
				a, _ := playbackApp(t)
				a.settings.AutoPlay = true
				a.router.Push(page)
				tt := newTester(t, a.view, 1000, 700)
				u := integrationUI{t, tt}
				if page != "/search" {
					for i := 0; i < 20 && !tt.HasText("Meteorite"); i++ {
						tt.Frame()
					}
					u.click("Meteorite")
					tt.Frame()
					u.must(a.current.Peek().VideoID == "song-two" && a.queue.source() == "Ameiro Playlist", "the playlist did not play: current %q, queue %v from %q", a.current.Peek().VideoID, ids(a.queue.items()), a.queue.source())
				}
				u.click(searchPlaceholder)
				tt.Type("pick")
				answerSuggestions(t, a, tt)
				mustShow(t, tt, "Pick One", "Pick Two")
				u.click("Pick Two")
				tt.Frame()
				u.must(a.current.Peek().VideoID == "pick-two" && slices.Equal(ids(a.queue.items()), []string{"pick-two", "radio-one", "radio-two"}) && a.queue.index() == 0 && a.queue.recStart() == 1 && a.queue.source() == "Pick Two" && a.queue.playlistMore() == "",
					"choosing the second suggestion: current %q, queue %v, index %d recStart %d source %q rest %q", a.current.Peek().VideoID, ids(a.queue.items()), a.queue.index(), a.queue.recStart(), a.queue.source(), a.queue.playlistMore())
				asked, _ := pickNextAsked.Load().(string)
				u.must(strings.Contains(asked, `"playlistId":"RDAMVMpick-two"`) && !strings.Contains(asked, `"playlistIndex"`) && !a.search.suggestOpen.Peek(), "recommendations asked with %s, suggestions open %v", asked, a.search.suggestOpen.Peek())
				u.click(searchPlaceholder)
				tt.Type(" again")
				answerSuggestions(t, a, tt)
				u.rightClick("Pick One")
				tt.Frame()
				u.click("Add to queue")
				tt.Frame()
				got := ids(a.queue.items())
				u.must(slices.Contains(got, "pick-one") && slices.Contains(got, "radio-one") && a.current.Peek().VideoID == "pick-two", "Add to queue left queue %v playing %q", got, a.current.Peek().VideoID)
			})
		})
	}
}

func TestSearchEpisodeTopResultPlays(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a, streams := playbackApp(t)
		a.router.Push("/search")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		tt.Frame()
		u.click("Search songs, albums, artists, podcasts")
		tt.Type("play episode result")
		tt.Key(0, ui.KeyEnter)
		answerSearch(t, a, tt)
		mustShow(t, tt, "Find Me feat.Hina from miolly", "Play")
		u.click("Play")
		tt.Frame()
		u.must(a.current.Peek().VideoID == "UZ83quirqLA", "the episode played video %q, want UZ83quirqLA", a.current.Peek().VideoID)
		waitFor(t, func() bool { return streams.asked("UZ83quirqLA") })
	})
}

func TestSearchShowsYouTubesFilters(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.router.Push("/search")
		a.runSearch("yor", "")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		answerSearch(t, a, tt)
		searches.Store(0)
		u.must(tt.HasText("Songs") && tt.HasText("Albums") && !tt.HasText("All"), "the filters are wrong: %q", tt.Texts())
		u.click("Songs")
		answerSearch(t, a, tt)
		u.must(searches.Load() == 1 && strings.Contains(searchBody(), "EgWKAQIIAWoSEAUQAxAJ") && tt.HasText("Filtered Song") && a.search.params == "EgWKAQIIAWoSEAUQAxAJ", "the filter did not search for itself: %q", tt.Texts())
		u.click("Clear filters")
		answerSearch(t, a, tt)
		u.must(tt.HasText("Search Result Song") && a.search.params == "" && searches.Load() == 2, "clearing the filter did not search again: %q", tt.Texts())
	})
}

func TestSearchLoadsTheNextPage(t *testing.T) {
	for _, remade := range []bool{false, true} {
		t.Run(strconv.FormatBool(remade), func(t *testing.T) {
			tear.Check(t, func(t *tear.T) {
				a := newTestApp(t)
				a.router.Push("/search")
				a.runSearch("yor", "")
				searchesMore.Store(0)
				tt := newTester(t, a.view, 1000, 700)
				u := integrationUI{t, tt}
				answerSearch(t, a, tt)
				if remade {
					a.router.Push("/explore")
					tt.Frame()
					a.router.Push("/search")
					u.frames(5)
					u.must(searchesMore.Load() > 0, "the search did not ask for the page after its results")
					tt.Frame()
					u.text("Later Song")
					for _, r := range a.page.Peek().rows {
						u.must(r.kind != rowMore, "a search offers the button that asks: %q", tt.Texts())
					}
					return
				}
				deadline := time.Now().Add(5 * time.Second)
				for !tt.HasText("Later Song") {
					if time.Now().After(deadline) {
						t.Fatalf("the next page never arrived (asked %d times): %q", searchesMore.Load(), tt.Texts())
					}
					tt.Frame()
					time.Sleep(5 * time.Millisecond)
				}
			})
		})
	}
}

func TestRightClickingASearchResultOffersItsMenu(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a, _ := playbackApp(t)
		a.router.Push("/search")
		tt := newTester(t, a.view, 1180, 850)
		u := integrationUI{t, tt}
		tt.Frame()
		u.click("Search songs, albums, artists, podcasts")
		tt.Type("yor mixed")
		tt.Key(0, ui.KeyEnter)
		answerSearch(t, a, tt)
		mustShow(t, tt, "Mixed Album", "Row Album", "Row Artist", "Row Playlist", "Row Song")
		for _, c := range []struct{ result, offer string }{
			{"Mixed Album", "Open album"}, {"Row Album", "Open album"}, {"Row Artist", "Go to artist"}, {"Row Playlist", "Open playlist"}, {"Row Song", "Add to queue"},
		} {
			u.noText(c.offer)
			u.rightClick(c.result)
			tt.Frame()
			u.must(tt.HasText(c.offer) && tt.HasText("Copy"), "right-clicking %q offered no %q: %q", c.result, c.offer, tt.Texts())
			a.menu.close()
			a.sync()
			tt.Frame()
		}
		route, _ := a.route()
		u.must(route.id == routeSearch && a.current.Peek().VideoID == "", "a right click left %q playing %q", route.id, a.current.Peek().VideoID)
	})
}

func TestTheHeroMenuOpensAgainAfterItCloses(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a, _ := playbackApp(t)
		tt := open(t, a, "/playlist/VLPL_songs")
		u := integrationUI{t, tt}
		tt.Frame()
		for round := range 2 {
			u.rightClick("More options for Ameiro Playlist")
			tt.Frame()
			u.must(a.menu.open.Peek() && tt.HasText("Delete playlist"), "right click %d opened no menu: %v %q", round+1, a.menu.opened("hero"), tt.Texts())
			a.menu.close()
			a.sync()
			tt.Frame()
		}
	})
}

func TestTheSongsToolbarStaysOnScreen(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a, _ := playbackApp(t)
		a.router.Push("/playlist/VLPL_songs")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		for i := 0; i < 20 && len(a.page.Peek().playable) == 0; i++ {
			tt.Frame()
		}
		tt.Frame()
		u.find("Sort: Original order")
		tt.Scroll(ui.Point{X: 700, Y: 500}, 0, 900)
		u.frames(3)
		u.must(a.page.Peek().scroll.Y() != 0, "the list did not scroll")
		sortControl := u.find("Sort: Original order")
		u.must(sortControl.H != 0 && sortControl.Y >= 60 && sortControl.Y <= 200, "the songs toolbar is at %v, not at the top of the list", sortControl)
		u.must(u.find("Similar songs").Y >= sortControl.Y, "the suggestions are above the pinned toolbar")
		u.find("Search in this playlist")
	})
}

func TestGlobalSearchKeepsItsPlaceAcrossPages(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		a.router.Push("/home")
		u.frames(5)
		home := u.find(searchPlaceholder)
		a.router.Push("/playlist/VLPL_songs")
		for i := 0; i < 20 && len(a.page.Peek().playable) == 0; i++ {
			tt.Frame()
		}
		u.frames(5)
		u.must(home == u.find(searchPlaceholder), "the global search moved between pages: home %v, playlist %v", home, u.find(searchPlaceholder))
	})
}

func TestPlaylistHeaderFollowsTheScroll(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a, _ := playbackApp(t)
		a.router.Push("/playlist/VLPL_songs")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		for i := 0; i < 20 && len(a.page.Peek().playable) == 0; i++ {
			tt.Frame()
		}
		tt.Frame()
		search := u.find(searchPlaceholder)
		u.must(!a.detailCompact.Peek() && !tt.HasText("Play playlist"), "compact header showed before scrolling: %q", tt.Texts())
		tt.Scroll(ui.Point{X: 700, Y: 500}, 0, 900)
		tt.Advance(500 * time.Millisecond)
		u.frames(5)
		u.must(a.detailCompact.Peek() && tt.HasText("Play playlist") && tt.HasText("Shuffle playlist") && u.find(searchPlaceholder) == search, "compact header or global search wrong after scroll: %q", tt.Texts())
		tt.Scroll(ui.Point{X: 700, Y: 500}, 0, -2000)
		tt.Advance(500 * time.Millisecond)
		u.frames(5)
		u.must(!a.detailCompact.Peek() && !tt.HasText("Play playlist") && u.find(searchPlaceholder) == search, "compact header did not leave at the top: %v, %q", a.detailCompact.Peek(), tt.Texts())
	})
}

func TestBrowsingFromHomeIntoAnAlbum(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.router.Push("/home")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		tt.Frame()
		u.click("Deep Focus")
		tt.Frame()
		u.must(strings.HasPrefix(a.router.Path(), "/album/") && tt.HasText("Album Track One"), "the album did not open: %q at %q", tt.Texts(), a.router.Path())
	})
}

func TestAnAlbumCoverFliesFromItsCard(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.router.Transition = ui.PageNone
		a.router.Push("/home")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		tt.Frame()
		card := u.find("Deep Focus")
		u.click("Deep Focus")
		tt.Advance(2 * time.Second)
		u.frames(5)
		rest := u.find("More options for Deep Focus")
		a.router.Back()
		tt.Advance(2 * time.Second)
		u.frames(5)
		u.click("Deep Focus")
		flying := u.find("More options for Deep Focus")
		u.must(flying.X >= card.X-30 && flying.X <= card.X+30, "the cover started at %v, not at its card's x=%.0f", flying, card.X)
		tt.Advance(2 * time.Second)
		u.frames(5)
		landed := u.find("More options for Deep Focus")
		u.must(landed.X-rest.X >= -2 && landed.X-rest.X <= 2 && landed.Y-rest.Y >= -2 && landed.Y-rest.Y <= 2, "the cover landed at %.0f,%.0f, not at %.0f,%.0f", landed.X, landed.Y, rest.X, rest.Y)
	})
}

// shelvesMusic serves a home page of shelves that scroll both ways, whose cards
// open a long playlist.
type shelvesMusic struct{ fakeMusic }

func (m shelvesMusic) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := m.fakeMusic.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(response.Body)
	if string(body) == homeResponse {
		var shelves []string
		for i := range 4 {
			var cards []string
			for j := range 9 {
				cards = append(cards, fmt.Sprintf(`{"musicTwoRowItemRenderer":{"title":{"runs":[{"text":"Card %d-%d"}]},"thumbnailRenderer":{"musicThumbnailRenderer":{"thumbnail":{"thumbnails":[{"url":"https://img.test/%d%d=w544-h544-l90-rj"}]}}},"navigationEndpoint":{"browseEndpoint":{"browseId":"VLPL_paginated"}}}}`, i, j, i, j))
			}
			shelves = append(shelves, fmt.Sprintf(`{"musicCarouselShelfRenderer":{"header":{"musicCarouselShelfBasicHeaderRenderer":{"title":{"runs":[{"text":"Shelf %d"}]}}},"contents":[%s]}}`, i, strings.Join(cards, ",")))
		}
		body = []byte(`{"contents":{"sectionListRenderer":{"contents":[` + strings.Join(shelves, ",") + `]}}}`)
	}
	response.Body = io.NopCloser(bytes.NewReader(body))
	return response, err
}

func TestCoversStayBelowTheBars(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		scroll := tear.Float32Range(0, 260).Draw(t, "scroll")
		sideways := tear.SampledFrom([]float32{0, 300}).Draw(t, "sideways")
		shelf := tear.IntRange(0, 2).Draw(t, "shelf")
		heroScroll := tear.SampledFrom([]float32{0, 60}).Draw(t, "hero scroll")
		openCard := tear.Bool().Draw(t, "open a card")

		a, _ := playbackApp(r)
		a.thumbs.Close()
		var art artFlag
		a.thumbs = artwork.New(&http.Client{Transport: redArt{R: 255, B: 255}}, art.loaded)
		r.Cleanup(a.thumbs.Close)
		a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: shelvesMusic{}}})
		a.current.Set(youtube.MusicItem{VideoID: "playing", Title: "Playing"})
		a.router.Push("/home")
		tt := newTester(r, a.view, 1000, 700)
		settle := func() {
			art.pump(a)
			tt.Advance(time.Second)
			tt.Frame()
		}
		// covered counts the cover pixels on the rail, the top bar and the
		// player bar, in the part it covers from the start of its slide in.
		covered := func() (n int) {
			img := tt.Image()
			for _, bar := range []image.Rectangle{image.Rect(0, 0, 94, 700), image.Rect(130, 10, 960, 76), image.Rect(200, 640, 960, 670)} {
				for y := bar.Min.Y; y < bar.Max.Y; y += 4 {
					for x := bar.Min.X; x < bar.Max.X; x += 4 {
						if c := img.RGBAAt(x, y); c.R > 200 && c.G < 80 && c.B > 200 {
							n++
						}
					}
				}
			}
			return n
		}
		watch := func(what string) {
			for frame := range 6 {
				tt.Advance(35 * time.Millisecond)
				tt.Frame()
				n := covered()
				r.must(n == 0, "%s: covers paint over the bars in frame %d (%d pixels)", what, frame, n)
			}
			settle()
		}
		frameUntil(r, tt, "the covers did not load", func() bool {
			art.pump(a)
			c := tt.Image().RGBAAt(200, 200)
			return c.R > 200 && c.G < 80 && c.B > 200
		})
		tt.Scroll(ui.Point{X: 600, Y: 400}, 0, scroll)
		settle()

		if !openCard {
			click(r, tt, "Up next")
			settle()
			click(r, tt, "Close the player")
			watch("closing the player")
			return
		}
		visible := func() ui.Point {
			card := playbackFind(r, tt, fmt.Sprintf("Card %d-3", shelf))
			top, bottom := max(card.Y, 88), min(card.Y+cardArt, 580)
			if top >= bottom {
				t.Skip("the card is under a bar")
			}
			return ui.Point{X: card.X + 20, Y: (top + bottom) / 2}
		}
		tt.Scroll(visible(), sideways, 0)
		settle()
		tt.ClickAt(visible())
		watch("opening a card")
		r.must(strings.HasPrefix(a.router.Path(), "/playlist/"), "the card opened %q", a.router.Path())
		tt.Scroll(ui.Point{X: 600, Y: 400}, 0, heroScroll)
		settle()
		r.must((a.page.Peek().scroll.Y() > 0) == (heroScroll > 0), "the playlist scrolled to %v, want %v", a.page.Peek().scroll.Y(), heroScroll)
		a.router.Back()
		watch("going back")
	})
}

func TestSearchSuggestionsReadAsAList(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.router.Push("/home")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		tt.Frame()
		u.click(searchPlaceholder)
		tt.Type("yor")
		answerSuggestions(t, a, tt)
		field, ok := tt.AccessNamed(searchPlaceholder)
		_, list := tt.AccessByRole(ui.RoleList, "Search suggestions")
		u.must(ok && field.AutoComplete == ui.AutoCompleteList && list, "the search field completes with %v, found %v, list %v: %q", field.AutoComplete, ok, list, tt.Texts())
		first, ok := tt.AccessByRole(ui.RoleListItem, "Yorushika")
		u.must(ok && first.PosInSet == 1 && first.SetSize == 4 && !first.Focused, "the first suggestion is %+v, want 1 of 4 unfocused", first)
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		first, _ = tt.AccessByRole(ui.RoleListItem, "Yorushika")
		u.must(first.Focused, "the first option is not active after Down: %+v", first)
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		second, ok := tt.AccessByRole(ui.RoleListItem, "Yorushika songs")
		u.must(ok && second.Focused && second.PosInSet == 2, "the second option is %+v after another Down", second)
		first, _ = tt.AccessByRole(ui.RoleListItem, "Yorushika")
		u.must(!first.Focused, "the first option stayed active after the arrows moved")
	})
}

func TestSettingsPersistAcrossRestarts(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		path := filepath.Join(t.TempDir(), "settings.json")
		a := newTestApp(t)
		a.saver.Path = path
		a.router.Push("/settings")
		tt := newTester(t, a.view, 1000, 1400)
		u := integrationUI{t, tt}
		u.click("Dark")
		a.saver.Wait()
		if got := settings.Load(path); got.Mode != "dark" {
			t.Errorf("the mode came back as %q", got.Mode)
		}
		u.click("Rose")
		a.saver.Wait()
		if got := settings.Load(path); got.Mode != "dark" || got.Seed != "#d81b78" {
			t.Errorf("settings came back as %+v", got)
		}
	})
}

func TestMakingAPlaylistFromTheLibrary(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		playlistCreates.Store(0)
		a := signedInApp(t)
		a.router.Push("/library")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		tt.Frame()
		u.click("New playlist")
		tt.Frame()
		a.newPlaylist.Peek().name.Set("Late night")
		tt.Frame()
		u.click("Create")
		tt.Frame()
		u.must(playlistCreates.Load() == 1 && a.newPlaylist.Peek() == nil, "playlist creates = %d, dialog %#v", playlistCreates.Load(), a.newPlaylist.Peek())
		tt.Frame()
		u.text("Created “Late night”")
	})
}

func TestMakingAPlaylistFromAnEmptyLibrary(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		emptyLibrary.Store(true)
		t.Cleanup(resetFakes)
		playlistCreates.Store(0)
		a := signedInApp(t)
		a.router.Push("/library")
		tt := ui.NewTester(a.view, 1000, 700)
		tt.Frame()

		if !tt.HasText("Your library is empty") {
			t.Errorf("the empty library lost its message: %q", tt.Texts())
		}
		if err := tt.Click("New playlist"); err != nil {
			t.Fatalf("an empty library offers no way to make a playlist: %v %q", err, tt.Texts())
		}
		tt.Frame()
		a.newPlaylist.Peek().name.Set("First")
		tt.Frame()
		if err := tt.Click("Create"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if playlistCreates.Load() != 1 {
			t.Fatalf("playlist creates = %d", playlistCreates.Load())
		}
	})
}

func TestAddingASongToAPlaylist(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		t.Run(strconv.FormatBool(duplicate), func(t *testing.T) {
			tear.Check(t, func(t *tear.T) {
				resetFakes()
				t.Cleanup(resetFakes)
				duplicateWrites.Store(duplicate)
				a := signedInApp(t)
				tt := newTester(t, a.view, 1180, 850)
				u := integrationUI{t, tt}
				card := u.find("Ambient One")
				tt.MoveTo(ui.Point{X: card.X + card.W/2, Y: card.Y + card.H/2})
				tt.Frame()
				u.click("More options for Ambient One")
				tt.Frame()
				u.click("Add to playlist")
				tt.Frame()
				u.click("Add to Hype")
				tt.Frame()
				write := written()
				u.must(strings.HasSuffix(write.endpoint, "/browse/edit_playlist") && write.body["playlistId"] == "PLhype", "write = %#v", write)
				if duplicate {
					u.must(a.addToPlaylist.Peek() == nil && tt.HasText("“Ambient One” is already in “Hype”"), "the duplicate was not announced: %q", tt.Texts())
				} else {
					u.text("Added “Ambient One” to “Hype”")
				}
			})
		})
	}
}

func TestSessionRestoreAndSignOut(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		store := &memoryStore{cookie: "SAPISID=fresh"}
		a.account.creds.store = store
		a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
			return youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: refusingMusic{fresh: "SAPISID=fresh"}}})
		}
		a.restoreAccount()
		if !a.signedIn() {
			t.Fatalf("the saved session did not sign in; notice %q", a.notice)
		}
		a.signOut()
		if a.signedIn() || store.cookie != "" {
			t.Errorf("sign-out left signedIn=%v, saved cookie %q", a.signedIn(), store.cookie)
		}
	})
}

func TestRefusedSessionStaysSignedOut(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.account.creds.store = &memoryStore{cookie: "SAPISID=stale"}
		a.settings.SignInSource = "Browser"
		a.account.sources = func() []cookies.Source {
			return []cookies.Source{{Label: "Browser", Read: func(context.Context) (string, error) { return "SAPISID=stale", nil }}}
		}
		a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
			return youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: refusingMusic{fresh: "SAPISID=fresh"}}})
		}
		a.restoreAccount()
		if a.signedIn() || !strings.Contains(a.notice, "session expired") {
			t.Errorf("a refused session signedIn=%v notice=%q", a.signedIn(), a.notice)
		}
	})
}

func TestHistoryLoadMergesPendingPlays(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.historyPath = filepath.Join(t.TempDir(), "history.json")
		t.Cleanup(a.historyWriter.Wait)
		var finish func()
		a.run = func(work func()) { finish = work }
		a.loadHistory()
		a.recordHistory(youtube.MusicItem{VideoID: "new", Title: "New"})
		if err := os.WriteFile(a.historyPath, []byte(`[{"videoId":"old","playedAt":"2026-01-01T00:00:00Z"}]`), 0o600); err != nil {
			t.Fatal(err)
		}
		a.run = func(work func()) { work() }
		finish()
		if got := a.history.Peek(); len(got) != 2 || got[0].VideoID != "old" || got[1].VideoID != "new" {
			t.Fatalf("history = %+v", got)
		}
	})
}

func TestClearHistoryFromSettings(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.historyPath = filepath.Join(t.TempDir(), "history.json")
		a.loadHistory()
		a.recordHistory(youtube.MusicItem{VideoID: "a", Title: "A", Subtitle: "X"})
		a.recordHistory(youtube.MusicItem{VideoID: "b", Title: "B", Subtitle: "Y"})
		a.historyWriter.Wait()
		if got := history.Read(a.historyPath); len(got) != 2 {
			t.Fatalf("saved %d plays, want 2", len(got))
		}
		a.router.Push("/settings")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		tt.Frame()
		u.click("Search settings")
		tt.Type("history")
		tt.Frame()
		u.text("2 plays are kept on this device")
		u.click("Clear history")
		u.must(len(a.history.Peek()) == 2, "the first click cleared the history without asking")
		u.click("Keep")
		u.click("Clear history")
		u.click("Delete all plays")
		a.historyWriter.Wait()
		u.must(len(a.history.Peek()) == 0 && len(history.Read(a.historyPath)) == 0, "history left: %d in memory, %d on disk", len(a.history.Peek()), len(history.Read(a.historyPath)))
		tt.Frame()
		u.text("No plays are kept on this device.")
		a.router.Push("/stats")
		tt.Frame()
		u.must(history.Summarize(a.history.Peek(), time.Now(), 14).Plays == 0, "the stats still count cleared plays")
	})
}

func TestClearHistoryWhileItLoads(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.historyPath = filepath.Join(t.TempDir(), "history.json")
		if err := os.WriteFile(a.historyPath, []byte(`[{"videoId":"old","playedAt":"2026-01-01T00:00:00Z"}]`), 0o600); err != nil {
			t.Fatal(err)
		}
		var finish func()
		a.run = func(work func()) { finish = work }
		a.loadHistory()
		a.clearHistory()
		a.run = func(work func()) { work() }
		finish()
		a.historyWriter.Wait()
		if len(a.history.Peek()) != 0 || len(history.Read(a.historyPath)) != 0 {
			t.Errorf("the read brought plays back: %d in memory, %d on disk", len(a.history.Peek()), len(history.Read(a.historyPath)))
		}
	})
}

func TestHistoryPageMergesAccountAndLocalPlays(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		a := signedInApp(t)
		a.settings.AutoPlay = false
		now := time.Now()
		a.historyLoaded.Set(true)
		a.history.Set([]history.Entry{
			{VideoID: "shared-today", Title: "Shared Today", Artist: "Local Artist", PlayedAt: now.Add(-time.Minute)},
			{VideoID: "local-yesterday", Title: "Local Yesterday", Artist: "Local Artist", PlayedAt: now.AddDate(0, 0, -1)},
			{VideoID: "local-week", Title: "Local Week", Artist: "Local Artist", PlayedAt: now.AddDate(0, 0, -3)},
		})
		a.router.Push("/history")
		tt := newTester(t, a.view, 1000, 900)
		u := integrationUI{t, tt}
		tt.Frame()
		u.must(historyLoads.Load() == 1, "the account history was read %d times, want 1", historyLoads.Load())
		mustShow(t, tt, "Phone Today", "Shared Today", "Phone Yesterday", "Phone Week", "Phone Old", "Local Yesterday", "Local Week")
		texts := tt.Texts()
		at := func(s string) int { return slices.Index(texts, s) }
		shared := 0
		for _, item := range a.page.Peek().playable {
			if item.VideoID == "shared-today" {
				shared++
			}
		}
		u.must(shared == 1 && at("Today") < at("Shared Today") && at("Shared Today") < at("Phone Today") &&
			at("Yesterday") < at("Local Yesterday") && at("Local Yesterday") < at("Phone Yesterday") &&
			at("This week") < at("Local Week") && at("Local Week") < at("Phone Week"),
			"local plays are not folded once before account plays: %d, %q", shared, texts)
		firstRequest := make(chan string, 1)
		a.streams = audio.NewURLs(func(_ context.Context, videoID string) (string, time.Duration, error) {
			select {
			case firstRequest <- videoID:
			default:
			}
			return "", 0, errors.New("no network in tests")
		})
		u.click("Phone Old")
		tt.Frame()
		select {
		case videoID := <-firstRequest:
			u.must(videoID == "phone-old", "clicking the account play requested %q first, want phone-old", videoID)
		default:
			t.Fatal("clicking the account play did not request audio")
		}
	})
}

func TestHistoryPageWithoutAccount(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		a := newTestApp(t)
		a.historyLoaded.Set(true)
		tt := open(t, a, "/history")
		u := integrationUI{t, tt}
		u.must(historyLoads.Load() == 0, "a signed-out app asked YouTube for history %d times", historyLoads.Load())
		mustShow(t, tt, "History", "No listening history yet", "Songs you play in Meiro show up here.")
		mustNotShow(t, tt, "Today", "Phone Today")
		a.history.Set([]history.Entry{{VideoID: "local-today", Title: "Local Today", Artist: "Local Artist", PlayedAt: time.Now()}})
		a.bumpHistory()
		tt.Frame()
		mustShow(t, tt, "Today", "Local Today")
		mustNotShow(t, tt, "Phone Today", "This week")
	})
}

func TestHistoryPageKeepsLocalPlaysWhenYouTubeFails(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		historyFails.Store(true)
		t.Cleanup(resetFakes)
		a := signedInApp(t)
		a.historyLoaded.Set(true)
		a.history.Set([]history.Entry{{VideoID: "local-today", Title: "Local Today", Artist: "Local Artist", PlayedAt: time.Now()}})
		tt := open(t, a, "/history")
		u := integrationUI{t, tt}
		u.must(historyLoads.Load() == 1, "the account history was read %d times, want 1", historyLoads.Load())
		mustShow(t, tt, "Today", "Local Today")
		mustNotShow(t, tt, "Retry", "Could not load this page", "Phone Today")
	})
}

func TestHistoryPageOffersRetryWhenOnlyYouTubeFails(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		historyFails.Store(true)
		a := signedInApp(t)
		a.historyLoaded.Set(true)
		tt := open(t, a, "/history")
		u := integrationUI{t, tt}
		mustShow(t, tt, "Could not load this page", "Could not load your YouTube Music history.", "Retry")
		historyFails.Store(false)
		u.click("Retry")
		tt.Frame()
		mustShow(t, tt, "Phone Today")
		mustNotShow(t, tt, "Retry", "Could not load this page")
		u.must(historyLoads.Load() == 2, "the account history was read %d times, want 2", historyLoads.Load())
	})
}

func TestAboutLinks(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := signedInApp(t)
		var opened []string
		a.openURL = func(link string) error { opened = append(opened, link); return nil }
		a.router.Push("/settings")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		tt.Frame()
		u.click("Search settings")
		tt.Type("report problem")
		tt.Frame()
		u.click("Report a problem")
		u.must(len(opened) == 1, "opened %d links, want 1", len(opened))
		link, err := url.Parse(opened[0])
		u.must(err == nil && link.Host == "github.com" && link.Path == "/elianiva/meiro/issues/new" && !strings.Contains(opened[0], "SAPISID"), "unexpected link %s (%v)", opened[0], err)
		q := link.Query()
		u.must(q.Get("template") == "bug_report.yml" && strings.HasPrefix(q.Get("os-version"), runtime.GOOS+" ") && strings.Contains(q.Get("tools"), "yt-dlp: ") && strings.Contains(q.Get("tools"), "ffmpeg: "), "form fields = %v", q)
		u.click("Clear search")
		tt.Frame()
		u.click("Search settings")
		tt.Type("ko-fi")
		tt.Frame()
		u.click("Open Ko-fi")
		u.must(len(opened) == 2 && opened[1] == kofiURL, "opened %v, want %q", opened, kofiURL)
	})
}

type rejectingMusic struct{}

func (rejectingMusic) RoundTrip(request *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusUnauthorized, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
}

func TestRejectedSessionAsksToSignInAgain(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
			return youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: rejectingMusic{}}})
		}
		auth, err := youtube.NewCookieAuth("SAPISID=stale", youtube.CookieOptions{})
		if err != nil {
			t.Fatal(err)
		}
		a.account.session.Set(&session{client: a.account.newClient(auth)})
		a.router.Push("/library")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		tt.Frame()
		tt.Frame()
		u.must(!a.signedIn(), "a rejected session is still in use")
		mustShow(t, tt, "Your session expired", "Sign in again to see your songs, albums and playlists.")
		u.click("Sign in")
		tt.Frame()
		u.must(a.account.signIn.open.Peek(), "Sign in did not open the dialog")
	})
}

func TestFailedBrowserImportOffersPastingTheCookieHeader(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.account.sources = func() []cookies.Source {
			return []cookies.Source{{Label: "Fakefox", Read: func(context.Context) (string, error) { return "", errors.New("no profile found") }}}
		}
		a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
			return youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: refusingMusic{fresh: "SAPISID=pasted"}}})
		}
		a.openSignIn()
		tt := newTester(t, a.view, 1000, 900)
		u := integrationUI{t, tt}
		tt.Frame()
		mustNotShow(t, tt, "To paste it:", "Import from a browser")
		u.click("Advanced")
		tt.Frame()
		u.text("To paste it:")
		u.noText("Importing from Fakefox did not work. Paste the Cookie header instead.")
		u.click("Import from a browser")
		tt.Frame()
		u.click("Fakefox")
		tt.Frame()
		mustShow(t, tt, "Importing from Fakefox did not work. Paste the Cookie header instead.", "no profile found")
		a.account.signIn.cookie.Set("SAPISID=pasted; other=1")
		a.submitSignIn()
		tt.Frame()
		u.must(a.signedIn() && !a.account.signIn.open.Peek(), "the pasted header did not sign in: signedIn=%v open=%v err=%q", a.signedIn(), a.account.signIn.open.Peek(), a.account.signIn.err.Peek())
	})
}

func TestSignInDialogScrollsInAShortWindow(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.openSignIn()
		a.account.signIn.advanced.Set(true)
		const height = 480
		tt := newTester(t, a.view, 800, height)
		u := integrationUI{t, tt}
		tt.Frame()
		panel := u.find("dialog-panel")
		u.must(panel.Y >= 0 && panel.Y+panel.H <= height, "the dialog is not inside the window: %+v", panel)
		const note = "Meiro saves the session in a file in its data folder that only your user can read. Sign out to remove Meiro's saved copy."
		if r, ok := tt.Find(note); ok && r.H > 0 && r.Y+r.H <= panel.Y+panel.H {
			t.Fatal("the end of the dialog is already in view, so the window is not shorter than it")
		}
		cancel, ok := tt.Find("Cancel")
		u.must(ok && (cancel.H == 0 || cancel.Y+cancel.H > panel.Y+panel.H), "Cancel is already inside the panel, at %+v; panel %+v", cancel, panel)
		tt.Scroll(ui.Point{X: panel.X + panel.W/2, Y: panel.Y + panel.H/2}, 0, 4000)
		tt.Frame()
		end, ok := tt.Find(note)
		u.must(ok && end.H != 0 && end.Y >= panel.Y && end.Y+end.H <= panel.Y+panel.H, "scrolling did not bring the end of the dialog into view: ok=%v %+v panel %+v", ok, end, panel)
		u.click("Cancel")
		u.must(!a.account.signIn.open.Peek(), "Cancel did not close the scrolled dialog")
	})
}

func TestEscapeClosesTheDialogAndLeavesThePlayer(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.editCurrent(func(c *youtube.MusicItem) { c.VideoID = "vid-3" })
		a.account.signIn.open.Set(true)
		tt := newTester(t, a.view, 800, 700)
		tt.Frame()
		a.nowPlaying.open.Set(true)
		tt.Frame()
		tt.Key(0, ui.KeyEscape)
		if a.account.signIn.open.Peek() || !a.nowPlaying.open.Peek() || a.nowPlaying.closing.Peek() {
			t.Fatalf("Escape left dialog %v, player %v closing %v", a.account.signIn.open.Peek(), a.nowPlaying.open.Peek(), a.nowPlaying.closing.Peek())
		}
	})
}

func TestEscapeClosesTheBrowserMenuBeforeTheDialog(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.account.sources = func() []cookies.Source { return []cookies.Source{{Label: "Fakefox"}} }
		a.openSignIn()
		a.account.signIn.advanced.Set(true)
		tt := newTester(t, a.view, 800, 900)
		u := integrationUI{t, tt}
		tt.Frame()
		u.click("Import from a browser")
		tt.Frame()
		u.text("Fakefox")
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		u.noText("Fakefox")
		u.must(a.account.signIn.open.Peek(), "Escape closed the dialog with the menu")
	})
}

func TestSignInWithABrowserWindow(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
			return youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: refusingMusic{fresh: "SAPISID=window"}}})
		}
		a.account.window = func(context.Context) (string, error) { return "", cookies.ErrWindowClosed }
		a.settings.SignInSource = "Fakefox"
		a.openSignIn()
		tt := newTester(t, a.view, 1000, 900)
		u := integrationUI{t, tt}
		tt.Frame()
		u.click("Sign in with a browser window")
		tt.Frame()
		u.must(!a.signedIn() && tt.HasText(cookies.ErrWindowClosed.Error()) && !tt.HasText("Importing from"), "a closed window did not say so: signedIn=%v %q", a.signedIn(), tt.Texts())
		a.account.window = func(context.Context) (string, error) { return "SAPISID=window; SID=1", nil }
		u.click("Sign in with a browser window")
		tt.Frame()
		u.must(a.signedIn() && !a.account.signIn.open.Peek() && a.settings.SignInSource == "", "the window did not sign in cleanly: signedIn=%v open=%v source=%q err=%q", a.signedIn(), a.account.signIn.open.Peek(), a.settings.SignInSource, a.account.signIn.err.Peek())
	})
}

func TestSignInWindowShowsTheFlatpakOverride(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.account.window = func(context.Context) (string, error) { return "", cookies.ErrNeedsHostAccess }
		a.openSignIn()
		tt := newTester(t, a.view, 1000, 900)
		u := integrationUI{t, tt}
		tt.Frame()
		u.click("Sign in with a browser window")
		tt.Frame()
		u.text(cookies.HostAccessCommand)
		u.click("Copy command")
		tt.Frame()
		u.must(tt.Clipboard() == cookies.HostAccessCommand, "clipboard = %q, want %q", tt.Clipboard(), cookies.HostAccessCommand)
		a.account.window = func(context.Context) (string, error) { return "", cookies.ErrWindowClosed }
		u.click("Sign in with a browser window")
		tt.Frame()
		u.must(!tt.HasText(cookies.HostAccessCommand) && tt.HasText(cookies.ErrWindowClosed.Error()), "a later failure still shows the override: %q", tt.Texts())
	})
}

func TestGoingBackRestoresWhereAPageWasScrolled(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.router.Push("/settings")
		tt := newTester(t, a.view, 1000, 500)
		u := integrationUI{t, tt}
		tt.Frame()
		tt.Scroll(ui.Point{X: 500, Y: 300}, 0, 1500)
		tt.Frame()
		u.must(a.page.Peek().scroll.Y() != 0, "settings did not scroll")
		a.navigate(routeStats)
		tt.Frame()
		a.router.Back()
		tt.Frame()
		u.must(a.router.Path() == "/settings" && a.page.Peek().scroll.Y() != 0, "settings did not come back where it was left: scrolled %v at %q", a.page.Peek().scroll.Y(), a.router.Path())
	})
}

func holdsPlaylist(a *app, id string) bool {
	held := func(items []youtube.MusicItem) bool {
		return slices.ContainsFunc(items, func(item youtube.MusicItem) bool { return strings.TrimPrefix(item.Target().ID, "VL") == id })
	}
	return held(a.page.Peek().feed.items) || slices.ContainsFunc(a.page.Peek().feed.sections, func(s youtube.MusicSection) bool { return held(s.Items) })
}

func TestDeletingAPlaylistAsksFirst(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		a := signedInApp(t)
		tt := open(t, a, "/library")
		u := integrationUI{t, tt}
		mustShow(t, tt, "Hype")
		ask := func() {
			u.rightClick("Hype")
			tt.Frame()
			u.text("Delete playlist")
			u.click("Delete playlist")
			tt.Frame()
		}
		ask()
		u.must(a.deletePlaylist.Peek() != nil && tt.HasText("“Hype” is deleted from your account") && playlistDeletes.Load() == 0, "the menu item asked no question: %v %q", a.deletePlaylist.Peek(), tt.Texts())
		u.click("Cancel")
		tt.Frame()
		u.must(a.deletePlaylist.Peek() == nil && playlistDeletes.Load() == 0 && holdsPlaylist(a, "PLhype"), "Cancel wrote %d deletes, holds=%v", playlistDeletes.Load(), holdsPlaylist(a, "PLhype"))
		ask()
		u.click("Delete")
		tt.Frame()
		write := written()
		u.must(playlistDeletes.Load() == 1 && strings.HasSuffix(write.endpoint, "/playlist/delete") && write.body["playlistId"] == "PLhype", "the answer wrote %d deletes: %s with %v", playlistDeletes.Load(), write.endpoint, write.body)
		u.must(a.deletePlaylist.Peek() == nil && !holdsPlaylist(a, "PLhype") && tt.HasText("Deleted “Hype”"), "the deleted playlist stayed: %v %q", a.deletePlaylist.Peek(), tt.Texts())
	})
}

func TestADeclinedPlaylistDeleteKeepsItsQuestion(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		refuseWrites.Store(true)
		a := signedInApp(t)
		tt := open(t, a, "/library")
		u := integrationUI{t, tt}
		mustShow(t, tt, "Hype")
		u.rightClick("Hype")
		tt.Frame()
		u.click("Delete playlist")
		tt.Frame()
		u.click("Delete")
		tt.Frame()
		u.must(a.deletePlaylist.Peek() != nil && a.deletePlaylist.Peek().err.Peek() != "" && !a.deletePlaylist.Peek().busy.Peek() && holdsPlaylist(a, "PLhype"), "a refused delete closed its question: %+v, holds=%v", a.deletePlaylist.Peek(), holdsPlaylist(a, "PLhype"))
	})
}

func TestTheCurrentTabPutsThePlayerAway(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a, _ := playbackApp(t)
		tt := open(t, a, "/home")
		a.nowPlaying.open.Set(true)
		a.nowPlaying.playerShown = true
		tt.Frame()
		u := integrationUI{t, tt}
		u.click("Home")
		tt.Frame()
		route, _ := a.route()
		u.must(route.nav == routeHome && (!a.nowPlaying.open.Peek() || a.nowPlaying.closing.Peek()), "the current tab moved to %q and left the player open", route.pattern)
	})
}

func TestAPlaylistShowsItsNextPageLoading(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		a := newTestApp(t)
		var pending func()
		a.run = func(work func()) {
			if a.pageSimilar.busy() && pending == nil {
				pending = work
				return
			}
			work()
		}
		a.router.Push("/playlist/VLPL_appended")
		tt := newTester(t, a.view, 1000, 700)
		tt.Frame()
		streaming := func() bool {
			return slices.ContainsFunc(a.page.Peek().rows, func(r row) bool { return r.kind == rowStreaming })
		}
		u := integrationUI{t, tt}
		u.must(pending != nil && streaming(), "the playlist shows no loading row while its later pages arrive: %v", a.page.Peek().rows)
		pending()
		tt.Frame()
		u.must(!streaming() && len(a.page.Peek().playable) == 246 && a.page.Peek().playable[245].VideoID == "track-245", "the loading row stays or songs are missing: %v", a.page.Peek().rows)
	})
}

func TestPlayingAPlaylistCardIncludesEverySong(t *testing.T) {
	for _, onPage := range []bool{false, true} {
		t.Run(strconv.FormatBool(onPage), func(t *testing.T) {
			tear.Check(t, func(t *tear.T) {
				resetFakes()
				a, _ := playbackApp(t)
				var pending func()
				held := false
				a.run = func(work func()) {
					if onPage && a.pageSimilar.busy() && !held {
						held = true
						return
					}
					if a.queueRest.busy() && pending == nil {
						pending = work
						return
					}
					work()
				}
				if onPage {
					a.router.Push("/playlist/PL_paginated")
					tt := newTester(t, a.view, 1000, 700)
					tt.Frame()
				}
				a.playCollection(youtube.MusicItem{PlaylistID: "PL_paginated", Title: "Large playlist"}, "large-playlist", false)
				u := integrationUI{t, nil}
				u.must(a.queue.len() == 100 && a.current.Peek().VideoID == "track-0" && pending != nil, "first page did not start before the rest: current=%q queue=%d pending=%t", a.current.Peek().VideoID, a.queue.len(), pending != nil)
				pending()
				u.must(a.queue.len() == 146 && a.queue.remaining() == 145 && a.queue.at(145).VideoID == "track-145", "card playback: queue=%d remaining=%d final=%q", a.queue.len(), a.queue.remaining(), a.queue.at(145).VideoID)
			})
		})
	}
}

func TestPlaylistRadioOnlyReadsTheFirstPage(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		a, _ := playbackApp(t)
		var continuations int
		a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(request.Body)
			if err != nil {
				return nil, err
			}
			request.Body = io.NopCloser(strings.NewReader(string(body)))
			if strings.Contains(string(body), `"continuation"`) {
				continuations++
			}
			return fakeMusic{}.RoundTrip(request)
		})}})
		a.startRadio(youtube.MusicItem{PlaylistID: "PL_paginated", Title: "Large playlist"}, "large-playlist")
		if a.current.Peek().VideoID == "" || a.queue.len() != 1 || continuations != 0 || a.queue.playlistMore() != "" {
			t.Fatalf("radio: current=%q queue=%d continuations=%d token=%q", a.current.Peek().VideoID, a.queue.len(), continuations, a.queue.playlistMore())
		}
	})
}

func TestPlaylistCardStillPlaysWhenItsContinuationFails(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		a, r := playbackApp(t)
		a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(request.Body)
			if err != nil {
				return nil, err
			}
			if strings.Contains(string(body), `"continuation":"playlist-tracks"`) {
				return &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: request}, nil
			}
			request.Body = io.NopCloser(strings.NewReader(string(body)))
			return fakeMusic{}.RoundTrip(request)
		})}})
		a.playCollection(youtube.MusicItem{PlaylistID: "PL_paginated", Title: "Large playlist"}, "large-playlist", false)
		if a.current.Peek().VideoID != "track-0" || a.queue.len() != 100 || !r.asked("track-0") || !strings.Contains(a.notice, "Could not load the rest") || a.queue.playlistMore() != "" {
			t.Fatalf("failed continuation: current=%q queue=%d notice=%q token=%q", a.current.Peek().VideoID, a.queue.len(), a.notice, a.queue.playlistMore())
		}
	})
}

func TestLatePlaylistSongsJoinTheShuffle(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		a, _ := playbackApp(t)
		var pending func()
		heldPage := false
		a.run = func(work func()) {
			if a.pageSimilar.busy() && !heldPage {
				heldPage = true
				return
			}
			if a.queueRest.busy() && pending == nil {
				pending = work
				return
			}
			work()
		}
		a.router.Push("/playlist/VLPL_paginated")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		u.click("Shuffle")
		u.click("Next")
		u.must(pending != nil && a.queue.index() == 1, "playlist continuation was not held while playback advanced")
		history, original := slices.Clone(a.queue.items()[:a.queue.index()+1]), slices.Clone(a.queue.data().shuffleKept)
		pending()
		u.must(a.queue.len() == 146 && slices.Equal(ids(a.queue.items()[:a.queue.index()+1]), ids(history)) && len(a.queue.data().shuffleKept) == 146, "late songs changed playback history or lost playlist songs")
		for i := 100; i < 146; i++ {
			original = append(original, youtube.MusicItem{VideoID: "track-" + strconv.Itoa(i)})
		}
		a.router.Push("/search")
		tt.Frame()
		u.click("Shuffle")
		u.must(slices.Equal(ids(a.queue.items()), ids(original)), "turning shuffle off did not restore late songs in playlist order")
	})
}

func TestSearchLoadsTheNextPageBeforeTheEndComesIntoView(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.router.Push("/search")
		a.runSearch("yor", "")
		tt := newTester(t, a.view, 1000, 700)
		u := integrationUI{t, tt}
		answerSearch(t, a, tt)
		tt.Frame()
		s := a.pageState()
		s.more = "search-more"
		for i := range 40 {
			s.items = append(s.items, youtube.MusicItem{VideoID: "filler-" + strconv.Itoa(i), Title: "Filler " + strconv.Itoa(i)})
		}
		a.page.Peek().changed()
		a.refresh()
		searchesMore.Store(0)
		tt.Frame()
		u.must(searchesMore.Load() == 0, "a page that fills the window asked for the next one at once")
		for range 40 {
			tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 150)
			u.must(a.page.Peek().scroll.Y() < a.page.Peek().scroll.MaxY()-1, "the end came into view before the next page was asked for")
			if searchesMore.Load() > 0 {
				return
			}
		}
		t.Fatal("scrolling to the end never asked for the next page")
	})
}

func TestSortingAPlaylistGlidesItsRowsToTheirNewPlaces(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a, _ := playbackApp(t)
		tt := open(t, a, "/playlist/VLPL_songs")
		u := integrationUI{t, tt}
		top := func(title string) float32 { return u.find(title).Y }
		first, last := top("Ameiro"), top("Ameiro Two")
		u.click("Sort descending")
		u.must(top("Ameiro") == first, "the row jumped to %v, it should start from %v", top("Ameiro"), first)
		tt.Advance(60 * time.Millisecond)
		tt.Frame()
		u.must(top("Ameiro") > first && top("Ameiro") < last, "the row is at %v mid-glide, want between %v and %v", top("Ameiro"), first, last)
		tt.Advance(time.Second)
		tt.Frame()
		u.must(top("Ameiro") == last, "the row settled at %v, want %v", top("Ameiro"), last)
	})
}

func TestSignInDialogFollowsATheme(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.settings.Seed, a.settings.Mode = "#6750a4", "light"
		a.openSignIn()
		tt := newTester(t, a.view, 800, 700)
		u := integrationUI{t, tt}
		tt.Frame()
		tt.Advance(time.Second)
		panel := u.find("dialog-panel")
		badge := func() style.Color {
			c := tt.Image().RGBAAt(int(panel.X)+40, int(panel.Y)+40)
			return style.RGB(c.R, c.G, c.B)
		}
		near := func(x, y style.Color) bool {
			d := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
			return d(x.R, y.R) <= 1 && d(x.G, y.G) <= 1 && d(x.B, y.B) <= 1
		}
		was := a.scheme().PrimaryContainer
		u.must(near(badge(), was), "the badge is %v, want the theme's %v", badge(), was)
		button := u.find("Sign in with a browser window")
		a.settings.Seed = "#006a60"
		a.touch(a.t.settings, a.t.theme)
		tt.Frame()
		tt.Advance(time.Second)
		now := a.scheme().PrimaryContainer
		u.must(now != was && near(badge(), now), "after theme change badge is %v, want %v (was %v)", badge(), now, was)
		u.must(u.find("Sign in with a browser window") == button, "the dialog moved: %+v, was %+v", u.find("Sign in with a browser window"), button)
	})
}
