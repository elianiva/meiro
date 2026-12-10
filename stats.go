package main

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"github.com/elianiva/meiro/internal/history"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

func (a *app) recordHistory(item youtube.MusicItem) {
	if item.VideoID == "" {
		return
	}
	a.loadHistory()
	a.history.Set(history.Append(a.history.Peek(), history.Entry{
		VideoID:   item.VideoID,
		Title:     item.Title,
		Artist:    shownArtist(item),
		Thumbnail: item.Thumbnail,
		Duration:  item.Duration,
		Kind:      string(item.Kind),
		PlayedAt:  time.Now(),
	}))
	a.bumpHistory()
	a.saveHistory()
}

// bumpHistory counts a change of the plays or of the account history.
func (a *app) bumpHistory() { a.historyRev.Update(func(v int) int { return v + 1 }) }

// historyStamp follows the plays and returns their count of changes, for a
// Watch that builds rows from them.
func (a *app) historyStamp() uint64 {
	a.history.Get()
	a.historyLoaded.Get()
	return uint64(a.historyRev.Get())
}

func (a *app) loadHistory() {
	if a.historyLoaded.Peek() || a.historyLoading {
		return
	}
	a.historyLoading = true
	path := a.historyPath
	spawn(a, func() []history.Entry { return history.Read(path) }, func(entries []history.Entry) {
		pending := len(a.history.Peek()) > 0
		if a.historyDiscard {
			entries, pending, a.historyDiscard = nil, true, false
		}
		a.history.Set(history.Append(entries, a.history.Peek()...))
		a.historyLoaded.Set(true)
		a.historyLoading = false
		a.bumpHistory()
		if pending {
			a.saveHistory()
		}
	})
}

func (a *app) saveHistory() {
	if a.historyPath == "" || !a.historyLoaded.Peek() {
		return
	}
	a.historyWriter.Save(a.historyPath, a.history.Peek())
}

func (a *app) clearHistory() {
	a.history.Set(nil)
	a.bumpHistory()
	if !a.historyLoaded.Peek() {
		a.historyDiscard = true
		a.loadHistory()
		return
	}
	a.saveHistory()
}

type statsMemo struct {
	summary history.Summary
	entries int
	last    time.Time
	days    int
	today   int
	valid   bool
}

func (a *app) statsSummary(now time.Time, days int) history.Summary {
	var last time.Time
	entries := a.history.Peek()
	if n := len(entries); n > 0 {
		last = entries[n-1].PlayedAt
	}
	memo := &a.stats
	today := history.CalendarDay(now)
	if memo.valid && memo.entries == len(entries) && memo.last.Equal(last) && memo.days == days && memo.today == today {
		return memo.summary
	}
	*memo = statsMemo{
		summary: history.Summarize(entries, now, days),
		entries: len(entries), last: last, days: days, today: today, valid: true,
	}
	return memo.summary
}

var statsRanges = []int{7, 14, 30}

type statsKey struct {
	days, rev, entries int
	loaded             bool
}

func (a *app) statsPage() {
	initial := 1
	for i, days := range statsRanges {
		if a.statsRangeDays == days {
			initial = i
		}
	}
	picked := ui.NewSignal(initial)
	ui.Watch(picked.Get, func(i, _ int) {
		if a.statsRangeDays != statsRanges[i] {
			a.statsRangeDays = statsRanges[i]
			a.touch(a.t.stats)
			a.sync()
		}
	})
	ui.ScrollView().Style(s.Grow(1), s.PaddingX(pageGutter), s.PaddingBottom(a.clearanceFor())).Children(func() {
		ui.Column().Style(s.MaxWidth(780), s.Gap(16)).Children(func() {
			ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
				settingLabel("Listening stats", "From plays on this device.").Style(s.Grow(1))
				m3.ButtonGroup("stats-range", picked, []string{"7 days", "14 days", "30 days"}, nil)
			})
			region(a, "the stats", func() statsKey {
				a.t.stats.Get()
				return statsKey{a.statsRangeDays, a.historyRev.Get(), len(a.history.Get()), a.historyLoaded.Get()}
			}, func(statsKey) {
				summary := a.statsSummary(ui.Current().Now(), a.statsRangeDays)
				if summary.Plays == 0 && a.historyLoaded.Peek() {
					a.message(m3.IconTrending, "No plays yet", "Songs you listen to in Meiro are counted here, for the last "+strconv.Itoa(a.statsRangeDays)+" days.", "", nil)
					return
				}
				a.statsTotals(summary)
				a.playsChart(summary)
				a.topList("Most played", summary.TopTracks, true)
				a.topList("Top artists", summary.TopArtists, false)
			})
		})
	})
}

func (a *app) statsTotals(summary history.Summary) {
	sc := m3.Live()
	ui.Row().Style(s.Gap(16)).Children(func() {
		for _, total := range []struct{ value, label string }{
			{strconv.Itoa(summary.Plays), "plays"},
			{strconv.Itoa(summary.Artists), "artists"},
		} {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(20), s.Gap(4), s.Radius(m3.ExtraLarge), s.Background(sc.SurfaceContainerLow)).Children(func() {
				m3.EmphasizedText(m3.DisplaySmall, total.value)
				m3.Text(m3.BodyMedium, total.label).Style(s.TextColor(sc.OnSurfaceVariant))
			})
		}
	})
}

func (a *app) playsChart(summary history.Summary) {
	sc := m3.Live()
	a.settingsCard("Plays per day", m3.IconTrending, func() {
		most := 1
		labels := make([]string, len(summary.ByDay))
		for i, d := range summary.ByDay {
			most = max(most, d.Plays)
			labels[i] = d.Day.Format("Jan 2")
		}
		x := chart.NewBand(labels...).Padding(0.35, 0.2)
		y := chart.NewLinear(0, float64(most)).Nice(4)
		chart.Plot(chart.Axes{Left: y.Ticks(4), Gap: 8}, func(area ui.Element) {
			area.Style(s.Height(180))
			for i, d := range summary.ByDay {
				span := x.Band(i)
				height := y.Span(0, float64(d.Plays))
				bar := chart.Rect(span, height)
				fill := sc.Primary
				if d.Plays == 0 {
					fill = sc.SurfaceContainerHighest
				}
				bar.Style(s.Background(fill), s.Radius(m3.Small))
			}
		}).Label("Plays per day")
	})
}

func (a *app) topList(title string, counts []history.Count, showArtist bool) {
	if len(counts) == 0 {
		return
	}
	a.settingsCard(title, m3.IconMusicNote, func() {
		ui.Column().Style(s.Gap(4)).Children(func() {
			for i, tc := range counts {
				ui.Row().Style(s.Gap(12), s.Align(s.Center), s.Padding(8, 4)).Children(func() {
					m3.Text(m3.TitleMedium, strconv.Itoa(i+1)+".").Style(s.Width(28), s.NoShrink(true), s.TextColor(m3.Live().OnSurfaceVariant))
					ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						name := tc.Title
						if name == "" {
							name = "Unknown track"
						}
						m3.EmphasizedText(m3.BodyLarge, name).Style(s.SingleLine(true))
						if showArtist && tc.Artist != "" {
							m3.Text(m3.BodySmall, tc.Artist).Style(s.SingleLine(true), s.TextColor(m3.Live().OnSurfaceVariant))
						}
					})
					m3.Text(m3.LabelLarge, pluralPlays(tc.Plays)).Style(s.TextColor(m3.Live().OnSurfaceVariant))
				})
			}
		})
	})
}

func pluralPlays(n int) string {
	if n == 1 {
		return "1 play"
	}
	return strconv.Itoa(n) + " plays"
}
