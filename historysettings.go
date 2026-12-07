package main

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/history"
	"github.com/elianiva/meiro/m3"
)

func (a *app) historyCard() {
	type historyKey struct {
		plays   int
		confirm bool
	}
	a.settingsCard("Listening history", m3.IconHistory, func() {
		region(a, "the history settings", func() historyKey {
			a.t.history.Get()
			if len(a.history) == 0 {
				a.confirmClearHistory = false
			}
			return historyKey{len(a.history), a.confirmClearHistory}
		}, func(k historyKey) {
			ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
				body := fmt.Sprintf("%d plays are kept on this device, for History and the stats. Meiro keeps the latest %d.", k.plays, history.MaxEntries)
				if k.plays == 0 {
					body = "No plays are kept on this device."
				}
				settingLabel("Plays", body).Style(s.Grow(1))
				switch {
				case k.plays == 0:
					m3.Button(m3.ButtonSpec{Label: "Clear history", Kind: m3.Tonal, Size: m3.Medium56, Disabled: true, Key: "clear-history"})
				case !k.confirm:
					m3.Button(m3.ButtonSpec{Label: "Clear history", Kind: m3.Tonal, Size: m3.Medium56, Key: "clear-history", OnClick: a.on(func() {
						a.confirmClearHistory = true
						a.touch(a.t.history)
					})})
				default:
					ui.Row().Style(s.Gap(8)).Children(func() {
						m3.Button(m3.ButtonSpec{Label: "Keep", Kind: m3.Outlined, Size: m3.Medium56, Key: "keep-history", OnClick: a.on(func() {
							a.confirmClearHistory = false
							a.touch(a.t.history)
						})})
						m3.Button(m3.ButtonSpec{Label: "Delete all plays", Kind: m3.Filled, Size: m3.Medium56, Key: "confirm-clear-history", OnClick: a.on(func() {
							a.confirmClearHistory = false
							a.clearHistory()
							a.touch(a.t.history)
						})})
					})
				}
			})
		})
		ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
			settingLabel("Listening stats", "Plays per day, most played tracks and artists.").Style(s.Grow(1))
			m3.Button(m3.ButtonSpec{Label: "Show stats", Kind: m3.Tonal, Size: m3.Medium56, Key: "show-stats", OnClick: a.on(func() { a.navigate(routeStats) })})
		})
	})
}
