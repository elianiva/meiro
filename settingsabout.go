package main

import (
	"context"
	"log"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/report"
	"github.com/elianiva/meiro/m3"
)

func (a *app) updatesCard() {
	a.settingsCard("Updates", m3.IconRefresh, func() {
		version := mygo.App.Version()
		if version == "" {
			version = "a development build"
		}
		if !a.desktop.updates() {
			settingLabel("Meiro "+version, "This copy updates itself once it is installed from a signed release. Development builds and package installs update another way.").Style(s.Grow(1))
			return
		}
		checks := settingSignal(a, updater.AutomaticChecks, updater.SetAutomaticChecks)
		downloads := settingSignal(a, updater.AutomaticDownloads, updater.SetAutomaticDownloads)
		ui.Column().Style(s.Gap(12)).Children(func() {
			ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
				settingLabel("Meiro "+version, updateSubtitle()).Style(s.Grow(1))
				m3.Button(m3.ButtonSpec{Label: "Check for updates", Kind: m3.Tonal, Size: m3.Medium56, Key: "check-updates", OnClick: updater.CheckForUpdates})
			})
			{
				ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
					settingLabel("Check automatically", "Look for a new version once a day.").Style(s.Grow(1))
					m3.Switch(checks, "Check automatically")
				})
				ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
					settingLabel("Install automatically", "Download in the background and switch at the next launch.").Style(s.Grow(1))
					m3.Switch(downloads, "Install automatically")
				})
			}
		})
	})
}

func updateSubtitle() string {
	if last := updater.LastCheck(); !last.IsZero() {
		return "Last checked " + last.Format("Jan 2, 15:04") + "."
	}
	return "Signed releases install themselves."
}

const kofiURL = "https://ko-fi.com/elianiva"

func (a *app) supportCard() {
	a.settingsCard("Ko-fi", m3.IconCoffee, func() {
		ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
			settingLabel("Buy me a coffee", "Meiro is free, with no ads and no paid tier.").Style(s.Grow(1))
			m3.Button(m3.ButtonSpec{Label: "Open Ko-fi", Kind: m3.Tonal, Size: m3.Medium56, Key: "open-kofi", OnClick: a.on(a.openKoFi)})
		})
	})
}

func (a *app) openKoFi() {
	spawn(a, func() error { return a.openURL(kofiURL) }, func(err error) {
		if err != nil {
			a.say("Could not open Ko-fi: " + err.Error())
		}
	})
}

func (a *app) loadToolVersions() {
	if a.toolsLoaded || a.toolsLookup.busy() {
		return
	}
	version := mygo.App.Version()
	startTask(a, &a.toolsLookup, reportTimeout, func(ctx context.Context) (report.Info, error) {
		return a.collectInfo(ctx, version), nil
	}, func(info report.Info, _ error) {
		a.tools, a.toolsLoaded = info, true
		a.touch(a.t.tools)
	})
}

func (a *app) toolsCard() {
	a.settingsCard("Playback tools", m3.IconSettings, func() {
		region(a, "the playback tools", func() uint64 { return a.t.tools.Get() }, func(uint64) {
			yt, ff := "Looking up…", "Looking up…"
			if a.toolsLoaded {
				yt, ff = a.tools.YtDlp, a.tools.FFmpeg
			}
			ui.Column().Style(s.Gap(22)).Children(func() {
				settingLabel("yt-dlp "+yt, "Finds the audio of each track. The full build includes it; the minimal build uses PATH and needs Node.js.")
				settingLabel("ffmpeg "+ff, "Decodes audio for playback. The full build includes it; the minimal build uses the version on PATH.")
			})
		})
	})
}

const reportTimeout = 15 * time.Second

func (a *app) reportCard() {
	sc := m3.Of().Scheme
	a.settingsCard("Support", m3.IconError, func() {
		ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
			settingLabel("Something not working?", "Open a new issue on GitHub with the Meiro, system, yt-dlp and ffmpeg versions filled in. Nothing about your account or listening is included.").Style(s.Grow(1))
			region(a, "the report button", func() bool { a.t.tools.Get(); return a.report.busy() }, func(busy bool) {
				m3.Button(m3.ButtonSpec{Label: "Report a problem", Kind: m3.Tonal, Size: m3.Medium56, Key: "report-problem", Disabled: busy, OnClick: a.on(a.reportProblem)})
			})
		})
		region(a, "the report error", func() string { a.t.tools.Get(); return a.reportError }, func(msg string) {
			if msg != "" {
				m3.Text(m3.BodyMedium, msg).Style(s.TextColor(sc.Error), s.MaxLines(3))
			}
		})
	})
}

func (a *app) reportProblem() {
	a.reportError = ""
	version := mygo.App.Version()
	defer a.touch(a.t.tools)
	startTask(a, &a.report, reportTimeout, func(ctx context.Context) (string, error) {
		return a.collectInfo(ctx, version).URL(), nil
	}, func(link string, err error) {
		defer a.touch(a.t.tools)
		if err == nil {
			err = a.openURL(link)
		}
		if err != nil {
			log.Printf("report: %v", err)
			a.reportError = "Could not open the browser: " + err.Error()
			a.touch(a.t.tools)
		}
	})
}

func (a *app) logsCard() {
	a.settingsCard("Logs", m3.IconFolder, func() {
		ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
			body := "Meiro keeps a log of what it does and what goes wrong, with no passwords or cookies in it."
			if a.logsDir == "" {
				body = "Meiro could not open its log file, so nothing is being logged."
			}
			settingLabel("Log files", body).Style(s.Grow(1))
			m3.Button(m3.ButtonSpec{Label: "Open logs folder", Kind: m3.Tonal, Size: m3.Medium56, Disabled: a.logsDir == "", Key: "open-logs", OnClick: a.on(a.openLogs)})
		})
	})
}

func (a *app) openLogs() {
	dir := a.logsDir
	if dir == "" {
		return
	}
	spawn(a, func() error { return a.openPath(dir) }, func(err error) {
		if err != nil {
			a.say("Could not open the logs folder: " + err.Error())
		}
	})
}
