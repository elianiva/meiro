package main

import (
	"log"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
)

const releasesURL = "https://github.com/elianiva/meiro/releases"

// toolHelpState is the tool help dialog of one opening: its dialog is made
// for the pointer, and closing it clears a.toolHelp.
type toolHelpState struct {
	open *ui.Signal[bool]
}

func (a *app) openToolHelp() {
	a.toolHelp = &toolHelpState{open: ui.NewSignal(true)}
	a.loadToolVersions()
}

func (a *app) toolHelpDialog() {
	d := a.toolHelp
	if d == nil {
		return
	}
	ui.Watch(d.open.Get, func(v, _ bool) {
		if !v && a.toolHelp == d {
			a.on(func() { a.toolHelp = nil })()
		}
	})
	sc := m3.Of().Scheme
	full := a.ytdlpBundled()
	m3.Dialog(d.open, 520, func() {
		m3.EmphasizedText(m3.HeadlineSmall, "yt-dlp may be out of date")
		m3.Text(m3.BodyMedium, "Meiro uses yt-dlp to find the audio of each track. YouTube changes often, and an old yt-dlp stops getting audio for some tracks. That is what “Requested format is not available” usually means.").
			Style(s.TextColor(sc.OnSurfaceVariant))
		region(a, "the tool versions", func() uint64 { return a.t.tools.Get() }, func(uint64) {
			version := "Looking up…"
			if a.toolsLoaded {
				version = a.tools.YtDlp
			}
			ui.Column().Style(s.Padding(12, 16), s.Gap(4), s.Radius(m3.Large), s.Background(sc.SurfaceContainerHighest)).Children(func() {
				if full {
					m3.EmphasizedText(m3.LabelLarge, "You use the full build")
					m3.Text(m3.BodyMedium, "It includes yt-dlp "+version+". Every release of Meiro ships the newest yt-dlp, so install the latest release.").Style(s.TextColor(sc.OnSurface))
				} else {
					m3.EmphasizedText(m3.LabelLarge, "You use the minimal build")
					m3.Text(m3.BodyMedium, "It uses yt-dlp "+version+" from your PATH. Update it yourself, for example with “yt-dlp -U” or your package manager. Or change to the full build, which includes the newest yt-dlp.").Style(s.TextColor(sc.OnSurface))
				}
			})
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			m3.Button(m3.ButtonSpec{Label: "Open releases page", Kind: m3.TextOnly, Key: "open-releases", OnClick: a.on(func() {
				if err := a.openURL(releasesURL); err != nil {
					log.Printf("opening the releases page: %v", err)
					a.say("Could not open the releases page: " + err.Error())
				}
			})})
			m3.Button(m3.ButtonSpec{Label: "Close", Key: "close-tool-help", OnClick: func() { d.open.Set(false) }})
		})
	})
}

func (a *app) ytdlpBundled() bool { return a.bundled("yt-dlp") }
