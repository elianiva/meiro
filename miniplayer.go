package main

import (
	"runtime"
	"sync/atomic"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
)

const (
	miniWidth  = 344
	miniArt    = 64
	miniHeight = 640

	miniPadding         = 12
	miniGap             = 8
	miniIconButtonSide  = 40
	miniVolumeSliderMax = miniWidth - 2*miniPadding - 2*(miniIconButtonSide+miniGap)
)

func (a *app) miniPlayer() {
	c := ui.Current()
	a.openTheme(c, false)
	vibrancy := c.Vibrancy()
	surface := func() s.Color {
		if vibrancy.Get() {
			return s.Transparent
		}
		return a.scheme().SurfaceContainer
	}
	col := ui.Column().Key("mini").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(miniPadding), s.Gap(miniGap), s.Background(surface))
	if runtime.GOOS != "darwin" {
		c.Root().Style(s.Background(s.Transparent))
		col.Style(s.Radius(m3.ExtraLarge))
	}
	col.Children(func() {
		ui.Column().Key("mini-content").Style(s.Grow(1), s.MinHeight(0), s.Gap(8)).Children(func() {
			ui.Row().Key("mini-player").Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				region(a, "the mini player cover", func() coverKey {
					return coverKey{a.current.Get().Thumbnail, a.current.Get().IsVideo()}
				}, func(k coverKey) {
					a.playerArtwork(&a.miniCover, k.thumb, playerArt, miniArt, m3.Large, func() {
						if k.video {
							m3.VideoBadge(miniArt)
						}
					})
				})
				region(a, "the mini player title", func() bool { return a.current.Get().VideoID == "" }, func(empty bool) {
					sc := m3.Live()
					if empty {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							m3.EmphasizedText(m3.TitleMedium, "Nothing playing").Style(s.TextColor(sc.OnSurface))
							m3.Text(m3.BodySmall, "Pick something in Meiro").Style(s.TextColor(sc.OnSurfaceVariant))
						})
					} else {
						a.trackLine(m3.TitleSmall, m3.BodySmall, false).Style(s.Grow(1))
						a.likeButton()
						a.dislikeButton()
					}
				})
			})
			a.scrubber()
			a.transport(48, 40, 4)
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				a.volumeControl(miniVolumeSliderMax)
				a.speedButton("mini-speed")
			})
			a.sidePanel(false, true, &a.nowPlaying.miniLyricsFollow)
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			m3.Button(m3.ButtonSpec{Label: "Open Meiro", Kind: m3.Tonal, Size: m3.Compact32, Key: "mini-open", OnClick: func() {
				a.desktop.closeMini()
				a.desktop.bringToFront()
			}})
			m3.Button(m3.ButtonSpec{Label: "Quit", Kind: m3.TextOnly, Size: m3.Compact32, Key: "mini-quit", OnClick: mygo.App.Quit})
		})
	})
}

type mini struct {
	win atomic.Pointer[mygo.Window]
}

func (d *desktop) showMini(view func(), shown func(bool)) {
	if d == nil || d.tray == nil {
		return
	}
	if d.mini.win.Load() != nil {
		return
	}
	fl := mygo.NewFlyout(mygo.FlyoutOptions{
		Tray:         d.tray,
		Placement:    mygo.PlacementBottom,
		Width:        miniWidth,
		Height:       miniHeight,
		Focusable:    true,
		Shadow:       true,
		Popover:      runtime.GOOS == "darwin",
		Vibrancy:     mygo.VibrancyPopover,
		CornerRadius: int(m3.ExtraLarge),
		Content:      ui.View(view),
	})
	d.mini.win.Store(fl)
	shown(true)
	fl.OnClosed(func() {
		d.mini.win.CompareAndSwap(fl, nil)
		d.update(func() { shown(false) })
	})
}

func (d *desktop) closeMini() {
	if d == nil {
		return
	}
	if fl := d.mini.win.Load(); fl != nil {
		fl.Close()
	}
}
