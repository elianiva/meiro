package main

import (
	"math"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/lyrics"
	"github.com/elianiva/meiro/m3"
)

const (
	notchWing          = 52
	notchOpenTarget    = 32
	notchLyricsWidth   = 480
	notchLyricsHeight  = 152
	notchRadius        = 20
	notchOpenDuration  = 240 * time.Millisecond
	notchCloseDuration = 200 * time.Millisecond
	notchCollapseDelay = 2 * time.Second
)

type notchState struct {
	cutout        *ui.Signal[mygo.Rectangle]
	expanded      *ui.Signal[bool]
	transitioning *ui.Signal[bool]
	staticScroll  *ui.ScrollState
	scrubbing     bool
	cover         coverState
	coverSmall    coverState
	// hover: the pointer is over the panel. controls are the buttons whose
	// press or keyboard focus keeps the panel open. ctx is the notch
	// window's context, which runs the timers; theme the theme of the
	// panel (white on black).
	hover    bool
	controls []*notchControl
	ctx      *ui.Context
	theme    *ui.Memo[*m3.Theme]
	// cancelCollapse cancels the timer of the auto collapse. settle is the
	// frame loop that ends an opening or closing once the animations rest.
	cancelCollapse func()
	settle         *ui.FrameLoop
}

type notchControl struct {
	el   ui.Element
	down bool
}

type notchWindow struct {
	win     atomic.Pointer[mygo.Window]
	bounds  mygo.Rectangle
	unwatch func()
}

func newNotchState() notchState {
	return notchState{
		cutout:        ui.NewSignal(mygo.Rectangle{}),
		expanded:      ui.NewSignal(false),
		transitioning: ui.NewSignal(false),
	}
}

func (n *notchState) resetLyrics() {
	if n.staticScroll != nil {
		n.staticScroll.ScrollTo(0, 0)
	}
	n.scrubbing = false
}

func (n *notchState) scroll() *ui.ScrollState {
	if n.staticScroll == nil {
		n.staticScroll = ui.NewScrollState()
	}
	return n.staticScroll
}

func (a *app) notchSetting() {
	on := ui.NewSignal(a.settings.ShowNotch)
	ui.Watch(on.Get, func(v, _ bool) {
		if v != a.settings.ShowNotch {
			a.settings.ShowNotch = v
			a.syncDesktop()
			a.saveSettings()
			a.sync()
		}
	})
	ui.Row().Key("notch-setting").Style(s.Gap(16), s.Align(s.Center), s.Padding(8, 0)).Children(func() {
		region(a, "the notch setting's description", func() string {
			a.t.settings.Get()
			description := "Show album art and playback beside the MacBook notch. Turn off to use the menu bar mini player."
			if !a.settings.ShowNotch {
				description = "The menu bar mini player is active. Turn on to use the MacBook notch."
			} else if !a.notchEnabled() {
				description = "The menu bar mini player is active until a display with a notch is available."
			}
			return description
		}, func(description string) {
			settingLabel("Notch player", description).Style(s.Grow(1))
		})
		m3.Switch(on, "Show notch player")
	})
}

func (a *app) setupNotch() {
	if runtime.GOOS != "darwin" || a.desktop == nil {
		return
	}
	refresh := func() {
		a.setNotchCutout(readNotchCutout())
	}
	a.desktop.notch.unwatch = mygo.Screen.OnDisplaysChanged(func() { a.update(refresh) })
	refresh()
}

func (a *app) setNotchCutout(cutout mygo.Rectangle) {
	a.notch.cutout.Set(cutout)
	a.syncDesktop()
}

func (a *app) notchEnabled() bool {
	cutout := a.notch.cutout.Get()
	return a.settings.ShowNotch && cutout.Width > 0 && cutout.Height > 0
}

func (n *notchState) bounds() mygo.Rectangle {
	cutout := n.cutout.Peek()
	w, h := cutout.Width+2*notchWing, cutout.Height+6
	if n.expanded.Peek() || n.transitioning.Peek() {
		w = max(w+2*notchOpenTarget, notchLyricsWidth)
		h += notchLyricsHeight
	}
	return mygo.Rectangle{X: cutout.X + (cutout.Width-w)/2, Y: cutout.Y, Width: w, Height: h}
}

func (a *app) syncNotch() {
	d := a.desktop
	if !a.notchEnabled() || a.current.Peek().VideoID == "" {
		a.notch.transitioning.Set(false)
		a.notch.expanded.Set(false)
		a.notch.scrubbing = false
		a.notchArm()
		if d != nil {
			d.closeNotch()
		}
		return
	}
	if d == nil || runtime.GOOS != "darwin" || d.quitting {
		return
	}
	bounds := a.notch.bounds()
	w := d.notch.win.Load()
	if w == nil {
		w = mygo.NewWindow(mygo.WindowOptions{
			Title: "Meiro Notch", X: bounds.X, Y: bounds.Y,
			Width: bounds.Width, Height: bounds.Height,
			Panel: true, Hidden: true, Frameless: true, Transparent: true,
			CornerRadius:  notchRadius,
			DisableResize: true, DisableMove: true, DisableShadow: true,
			Content: ui.View(a.notchView),
		})
		d.notch.win.Store(w)
		prepareNotchWindow(w)
		w.OnClose(func(e *mygo.CloseEvent) {
			if !d.quitting {
				e.PreventDefault()
				a.setNotchExpanded(false)
			}
		})
		w.OnClosed(func() { d.notch.win.CompareAndSwap(w, nil) })
		w.ShowInactive()
	}
	if d.notch.bounds != bounds {
		d.notch.bounds = bounds
		w.SetBounds(bounds)
	}
	setNotchFocusable(w, a.notch.expanded.Peek())
	w.Invalidate()
}

func (d *desktop) closeNotch() {
	if w := d.notch.win.Swap(nil); w != nil {
		w.Destroy()
	}
	d.notch.bounds = mygo.Rectangle{}
}

func (d *desktop) invalidateNotch() {
	if w := d.notch.win.Load(); w != nil {
		w.Invalidate()
	}
}

func (a *app) setNotchExpanded(open bool) {
	if a.notch.expanded.Peek() == open {
		return
	}
	a.notch.transitioning.Set(true)
	a.notch.expanded.Set(open)
	a.notch.scrubbing = false
	if n := &a.notch; n.settle != nil {
		n.settle.Start()
	}
	a.notchArm()
	if open {
		a.notch.resetLyrics()
		a.loadLyrics()
	}
	a.syncNotch()
	if a.desktop != nil {
		if w := a.desktop.notch.win.Load(); w != nil {
			if open {
				focusNotchWindow(w)
			} else {
				releaseNotchFocus(w)
			}
		}
	}
}

// notchRegion is region in the panel's own theme (white on black), which
// region's would replace with the app's.
func notchRegion[K comparable](a *app, where string, key func() K, build func(K)) {
	regionTheme(a, where, a.notch.theme.Get, key, build)
}

type notchKey struct {
	visible bool
	w, h    int
}

func (a *app) notchView() {
	c := ui.Current()
	a.openTheme(c, false)
	n := &a.notch
	n.ctx, n.hover, n.controls = c, false, nil
	c.Root().Style(s.Background(s.Transparent))
	white := s.RGB(255, 255, 255)
	n.theme = ui.NewMemo(func() *m3.Theme {
		theme := *a.th.Get()
		theme.Scheme.OnSurface, theme.Scheme.OnSurfaceVariant = white, white.Alpha(0.8)
		theme.Scheme.SurfaceContainerHighest = s.RGB(32, 32, 32)
		theme.Scheme.Primary, theme.Scheme.OnPrimary = white, s.RGB(0, 0, 0)
		return &theme
	})
	regionTheme(a, "the notch", n.theme.Get, func() notchKey {
		a.t.settings.Get()
		cutout := n.cutout.Get()
		return notchKey{a.current.Get().VideoID != "" && a.notchEnabled(), cutout.Width, cutout.Height}
	}, a.notchPanel)
	ui.Shortcut(0, ui.KeyEscape, a.on(func() {
		if n.expanded.Peek() {
			a.setNotchExpanded(false)
		}
	}))
}

// notchPanel is the notch's panel. It grows and fades with animated
// values that follow whether the panel is open.
func (a *app) notchPanel(k notchKey) {
	if !k.visible {
		return
	}
	c := ui.Current()
	n := &a.notch
	white := s.RGB(255, 255, 255)
	headerHeight := float32(k.h + 6)
	compactWidth := float32(k.w + 2*notchWing)
	fullWidth := max(compactWidth+2*notchOpenTarget, float32(notchLyricsWidth))
	open := ui.NewMemo(n.expanded.Get)
	shown := ui.NewMemo(func() bool { return n.expanded.Get() || n.transitioning.Get() })

	// The animations differ by direction, so the target is set with the
	// animation of the direction.
	reduced := func() bool { return c.Preferences().ReduceMotion }
	motion := func(open bool) (size, fade, header ui.Animation) {
		size = ui.Animation{Duration: notchCloseDuration, Ease: ui.EaseInOut}
		fade = ui.Animation{Duration: 100 * time.Millisecond, Ease: ui.EaseInOut, NonMotion: true}
		if open {
			size = ui.Animation{Duration: notchOpenDuration, Ease: ui.EaseOut}
			if !reduced() {
				fade = ui.Animation{Duration: 140 * time.Millisecond, Delay: 100 * time.Millisecond, Ease: ui.EaseInOut, NonMotion: true}
			}
		}
		return size, fade, ui.Animation{Duration: 100 * time.Millisecond, Ease: ui.EaseInOut, NonMotion: true}
	}
	target := func(open bool) float32 {
		if open {
			return 1
		}
		return 0
	}
	sizeA, fadeA, headerA := motion(n.expanded.Peek())
	size := ui.NewAnimated(target(n.expanded.Peek()), sizeA)
	fade := ui.NewAnimated(target(n.expanded.Peek()), fadeA)
	headerFade := ui.NewAnimated(target(n.expanded.Peek()), headerA)
	ui.Watch(open.Get, func(o, _ bool) {
		sizeA, fadeA, headerA := motion(o)
		size.Animate(target(o), sizeA)
		fade.Animate(target(o), fadeA)
		headerFade.Animate(target(o), headerA)
	})

	// The opening or closing ends, frame by frame, once every animation
	// rests.
	n.settle = ui.OnFrame(func(ui.Frame) bool {
		if !n.transitioning.Peek() {
			return false
		}
		if !size.Settled() || !fade.Settled() || !headerFade.Settled() {
			return true
		}
		n.transitioning.Set(false)
		a.syncNotch()
		a.notchArm()
		a.sync()
		return false
	})
	if !n.transitioning.Peek() {
		n.settle.Stop()
	}

	canvas := c.Size()
	// With reduced motion the panel keeps its size until the closing ends,
	// and then closes at once.
	grown := func() float32 {
		if reduced() && !open.Get() && shown.Get() {
			return 1
		}
		return size.Get()
	}
	width := func() float32 { return compactWidth + (fullWidth-compactWidth)*grown() }
	root := ui.Column().Key("notch").Style(s.Position(s.Absolute), s.Top(0), s.Background(s.RGB(0, 0, 0)), s.Radius(notchRadius), s.Overflow(s.Clip),
		s.Width(width), s.Height(func() float32 { return headerHeight + notchLyricsHeight*grown() }),
		s.Left(func() float32 { return (canvas.Get().Width - width()) / 2 })).Label("Notch panel")
	root.OnHover(func(in bool) {
		n.hover = in
		a.notchArm()
	})
	root.Children(func() {
		ui.Row().Key("notch-header").Style(s.Height(headerHeight), s.Width(s.Fill), s.NoShrink(true), s.Justify(s.Center)).Children(func() {
			ui.Show(shown, func() {
				launch := ui.ButtonBase().Key("notch-open")
				color := white.Alpha(0.7)
				hov, down := ui.NewSignal(false), ui.NewSignal(false)
				launch.OnHover(func(in bool) { hov.Set(in) })
				launch.Style(s.Position(s.Absolute), s.Left(func() float32 { return (width()-compactWidth)/2 - notchOpenTarget }), s.Top((headerHeight-notchOpenTarget)/2),
					s.Width(notchOpenTarget), s.Height(notchOpenTarget), s.Align(s.Center), s.Justify(s.Center), s.Radius(8), s.Cursor(s.CursorPointer), ui.LiveOpacity(fade),
					s.Background(func() s.Color {
						return m3.StateFill(s.Transparent, color, hov.Get(), down.Get(), launch.FocusVisible())
					})).
					Label("Open Meiro").Tooltip("Open Meiro").
					Disabled(func() bool { return !open.Get() || fade.Get() < 1 })
				launch.Children(func() {
					ui.Icon(m3.IconOpenInNew).Style(s.FontSize(16), s.TextColor(color))
				})
				a.trackInteraction(launch, down)
				launch.OnClick(a.on(func() {
					a.setNotchExpanded(false)
					a.desktop.bringToFront()
				}))
			})
			label := func() string {
				if open.Get() {
					return "Close notch lyrics"
				}
				return "Open notch lyrics"
			}
			toggle := a.on(func() { a.setNotchExpanded(!n.expanded.Peek()) })
			cover := ui.ButtonBase().Key("notch-cover").Style(s.Width(notchWing), s.Height(headerHeight), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Label(label)
			a.trackInteraction(cover, nil)
			cover.OnClick(toggle)
			cover.Children(func() {
				small := min(float32(26), headerHeight-10)
				ui.Box().Key("small-cover").Style(s.Position(s.Absolute), s.Left((notchWing-small)/2), s.Top((headerHeight-small)/2), s.Width(small), s.Height(small),
					s.Opacity(func() float32 { return 1 - headerFade.Get() })).Children(func() {
					notchRegion(a, "the notch's small cover", func() string { return a.current.Get().Thumbnail }, func(thumb string) {
						a.playerArtwork(&n.coverSmall, thumb, 96, small, 6)
					})
				})
				ui.Box().Key("collapse-arrow").Style(s.Position(s.Absolute), s.Left((notchWing-18)/2), s.Top((headerHeight-18)/2), s.Width(18), s.Height(18), ui.LiveOpacity(headerFade)).Children(func() {
					ui.Icon(m3.IconExpandLess).Style(s.FontSize(18), s.TextColor(white.Alpha(0.5)))
				})
			})
			ui.Box().Key("camera").Style(s.Width(float32(k.w)), s.Height(headerHeight)).PassThrough(true)
			indicator := ui.ButtonBase().Key("notch-indicator").Style(s.Width(notchWing), s.Height(headerHeight), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
				Label(func() string { return label() + " from playback indicator" })
			a.trackInteraction(indicator, nil)
			indicator.OnClick(toggle)
			indicator.Children(func() {
				type bars struct{ loading, playing bool }
				notchRegion(a, "the notch's playback indicator", func() bars {
					e := a.engine.Get()
					return bars{e.loading, e.playing && a.playErr.Get() == ""}
				}, func(b bars) {
					if b.loading {
						m3.LoadingIndicatorIn(20, white).Label("Buffering")
					} else {
						notchBars(b.playing, white)
					}
				})
			})
		})
		ui.Show(shown, func() { a.notchBody(headerHeight, fullWidth, width, fade, open) })
	})
}

// notchBody is the lyrics side of the panel, shown while it is open or
// moving.
func (a *app) notchBody(headerHeight, fullWidth float32, width func() float32, fade *ui.Animated, open *ui.Memo[bool]) {
	n := &a.notch
	white := s.RGB(255, 255, 255)
	reduced := ui.Current().Preferences().ReduceMotion
	body := ui.Row().Key("notch-lyrics").Style(s.Position(s.Absolute),
		s.Top(func() float32 {
			if reduced {
				return headerHeight
			}
			return headerHeight - 6*(1-fade.Get())
		}),
		s.Left(func() float32 { return (width() - fullWidth) / 2 }), s.Gap(14), s.Align(s.Center),
		s.Width(fullWidth), s.Height(notchLyricsHeight), s.Padding(8, 16, 16), ui.LiveOpacity(fade)).
		Disabled(func() bool { return !open.Get() })
	body.Children(func() {
		cover := ui.ButtonBase().Key("notch-album").Style(s.Width(76), s.Height(76), s.NoShrink(true), s.Radius(12), s.Cursor(s.CursorPointer)).Label("Open Now Playing").Tooltip("Open Now Playing").
			Disabled(func() bool { return !open.Get() || fade.Get() < 1 })
		hov, down := ui.NewSignal(false), ui.NewSignal(false)
		cover.OnHover(func(in bool) { hov.Set(in) })
		a.trackInteraction(cover, down)
		cover.Children(func() {
			notchRegion(a, "the notch's cover", func() string { return a.current.Get().Thumbnail }, func(thumb string) {
				a.playerArtwork(&n.cover, thumb, 192, 76, 12, func() {
					ui.Box().Key("cover-state").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Radius(12), s.Width(76), s.Height(76),
						s.Background(func() s.Color { return m3.StateFill(s.Transparent, white, hov.Get(), down.Get(), cover.FocusVisible()) }),
						s.BorderColor(white),
						s.BorderWidth(func() float32 {
							if cover.FocusVisible() {
								return 2
							}
							return 0
						})).PassThrough(true)
				}).Label("Album cover")
			})
		})
		cover.OnClick(a.on(func() {
			a.setNotchExpanded(false)
			a.openPlayer(a.nowPlaying.tab.Peek(), false)
			a.desktop.bringToFront()
			a.refresh()
		}))
		ui.Column().Key("notch-info").Style(s.Width(148), s.MinWidth(0), s.NoShrink(true), s.Gap(4)).Children(func() {
			notchRegion(a, "the notch's title", func() [2]string {
				return [2]string{a.current.Get().Title, shownArtist(a.current.Get())}
			}, func(t [2]string) {
				ui.Column().Key("notch-title").Style(s.Width(s.Fill)).Children(func() {
					ui.Text(t[0]).Style(s.FontSize(13), s.FontWeight(600), s.FixedLineHeight(18), s.TextColor(white), s.SingleLine(true))
					ui.Text(t[1]).Style(s.FontSize(11), s.FixedLineHeight(16), s.TextColor(white.Alpha(0.5)), s.SingleLine(true))
				})
			})
			a.notchProgress()
			a.notchTransport()
		})
		ui.Column().Key("notch-words").Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(s.Fill), s.MinHeight(0), s.Gap(4), s.Overflow(s.Clip)).Children(func() {
			a.notchLyrics()
			notchRegion(a, "the notch's lyrics source", func() string { a.t.lyrics.Get(); return a.nowPlaying.lyrics.footer }, notchSource)
		})
	})
}

// trackInteraction notes a control of the panel: while it is pressed or has
// the keyboard focus the panel does not collapse by itself. down, if given,
// follows its press.
func (a *app) trackInteraction(control ui.Element, down *ui.Signal[bool]) {
	n := &a.notch
	ctl := &notchControl{el: control}
	n.controls = append(n.controls, ctl)
	ui.OnCleanup(func() {
		n.controls = slices.DeleteFunc(n.controls, func(c *notchControl) bool { return c == ctl })
		a.notchArm()
	})
	control.OnFocus(func(bool) { a.notchArm() })
	control.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			ctl.down = true
		case ui.PointerRelease, ui.PointerCancel:
			ctl.down = false
		case ui.PointerMove:
			return
		default:
			return
		}
		if down != nil {
			down.Set(ctl.down)
		}
		a.notchArm()
	})
}

func (n *notchState) interacting() bool {
	for _, ctl := range n.controls {
		if ctl.down || ctl.el.FocusVisible() {
			return true
		}
	}
	return false
}

// notchArm starts the timer that collapses an open panel, once the pointer
// has left it and nothing in it is pressed, focused or dragged for
// notchCollapseDelay. Every change of those starts it over.
func (a *app) notchArm() {
	n := &a.notch
	if n.cancelCollapse != nil {
		n.cancelCollapse()
		n.cancelCollapse = nil
	}
	idle := func() bool {
		return n.expanded.Peek() && !n.transitioning.Peek() && !n.hover && !n.scrubbing && !n.interacting()
	}
	if n.ctx == nil || !idle() {
		return
	}
	n.cancelCollapse = n.ctx.After(notchCollapseDelay, func() {
		n.cancelCollapse = nil
		if idle() {
			a.setNotchExpanded(false)
			a.sync()
			return
		}
		a.notchArm()
	})
}

func (a *app) notchTransport() {
	ui.Row().Key("notch-transport").Style(s.Height(40), s.NoShrink(true), s.Gap(14), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		a.trackInteraction(m3.IconButton(m3.IconButtonSpec{Icon: m3.IconPrevious, Label: "Previous", Size: m3.ExtraSmall32, Key: "notch-previous", OnClick: a.on(a.previous)}), nil)
		type play struct{ loading, playing bool }
		notchRegion(a, "the notch's play button", func() play {
			e := a.engine.Get()
			return play{e.loading, e.playing}
		}, func(k play) {
			icon, label := m3.IconPlay, "Play"
			if k.loading {
				label = "Loading"
			} else if k.playing {
				icon, label = m3.IconPause, "Pause"
			}
			a.trackInteraction(m3.IconButton(m3.IconButtonSpec{Icon: icon, Label: label, Size: m3.ExtraSmall32, Loading: k.loading, Key: "notch-play-pause", OnClick: a.on(a.togglePlay)}), nil)
		})
		a.trackInteraction(m3.IconButton(m3.IconButtonSpec{Icon: m3.IconNext, Label: "Next", Size: m3.ExtraSmall32, Key: "notch-next", OnClick: a.on(a.advance)}), nil)
	})
}

// notchProgress is the position slider and the times under it. The
// position follows the playback (as it did in 0.11.1, the position of the
// player, not the scrub value); dragging it seeks on release.
func (a *app) notchProgress() {
	n := &a.notch
	white := s.RGB(255, 255, 255)
	notchRegion(a, "the notch's progress", func() time.Duration { return a.total.Get() }, func(total time.Duration) {
		known := total > 0
		hi := total.Seconds()
		if !known {
			hi = 1
		}
		seconds := func(v float64) time.Duration { return time.Duration(min(max(v, 0), hi) * float64(time.Second)) }
		at := func() float64 { return min(max(a.playbackPosition().Seconds(), 0), hi) }
		pos := ui.NewSignal(at())
		mine := pos.Peek() // the value last given by the playback, not by the user
		ui.Watch(func() float64 { a.pos.Get(); return at() }, func(v, _ float64) {
			if !n.scrubbing {
				mine = v
				pos.Set(v)
			}
		})
		ui.Column().Key("notch-progress").Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
			slider := ui.SliderBase(pos, 0, hi).Key("notch-position").
				Label("Notch position").Style(s.Height(20), s.Width(s.Fill), s.NoShrink(true), s.Cursor(s.CursorPointer)).Disabled(!known)
			hov, down := ui.NewSignal(false), ui.NewSignal(false)
			slider.OnHover(func(in bool) { hov.Set(in) })
			a.trackInteraction(slider, down)
			slider.OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerPress:
					if known && ev.Button == 0 {
						n.scrubbing = true
					}
				case ui.PointerRelease, ui.PointerCancel:
					if n.scrubbing {
						n.scrubbing = false
						mine = pos.Peek()
						a.scrub = mine
						a.seek(time.Duration(a.scrub * float64(time.Second)))
						a.notchArm()
						a.sync()
					}
				case ui.PointerMove:
				}
			})
			// A change by the keyboard seeks at once.
			ui.Watch(pos.Get, func(v, _ float64) {
				if v == mine {
					return
				}
				if known && !n.scrubbing {
					mine = v
					a.scrub = v
					a.seek(time.Duration(v * float64(time.Second)))
					a.notchArm()
					a.sync()
				}
			})
			slider.Draw(func(p *ui.Painter, r ui.Rect) {
				fraction := float32(min(max(pos.Peek()/hi, 0), 1))
				showThumb := known && (hov.Peek() || down.Peek() || slider.FocusVisible())
				track := ui.Rect{X: r.X + 3, Y: r.Y + r.H/2 - 1.5, W: r.W - 6, H: 3}
				p.Fill(track, white.Alpha(0.18), 1.5)
				if known {
					active := track
					active.W *= fraction
					p.Fill(active, white.Alpha(0.9), 1.5)
				}
				if showThumb {
					p.Fill(ui.Rect{X: track.X + track.W*fraction - 3, Y: r.Y + r.H/2 - 3, W: 6, H: 6}, white, 3)
				}
			})
			ui.Effect(func() {
				pos.Get()
				hov.Get()
				down.Get()
				slider.Repaint()
			})
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(func() string { return clock(seconds(pos.Get())) }).Style(s.FontSize(9), s.FixedLineHeight(12), s.TextColor(white.Alpha(0.45)), s.FontFeatures("tnum"), s.SingleLine(true))
				end := "--:--"
				if known {
					end = clock(total)
				}
				ui.Text(end).Style(s.FontSize(9), s.FixedLineHeight(12), s.TextColor(white.Alpha(0.45)), s.FontFeatures("tnum"), s.SingleLine(true))
			})
		})
	})
}

func notchBars(playing bool, color s.Color) {
	c := ui.Current()
	label := "Paused"
	if playing {
		label = "Playing"
	}
	animated := playing && !c.Preferences().ReduceMotion
	ui.Box().Key("notch-bars").Style(s.Width(24), s.Height(18)).Label(label).Draw(func(p *ui.Painter, r ui.Rect) {
		if animated {
			p.AnimationFrameRate(30)
		}
		t := float64(p.Now().UnixMilli()) / 1000
		for i := range 5 {
			h := float32(3)
			if animated {
				h += float32(12 * (0.5 + 0.5*math.Sin(t*(4+float64(i)*0.7)+float64(i)*1.9)))
			}
			p.Fill(ui.Rect{X: r.X + float32(i)*5, Y: r.Y + (r.H-h)/2, W: 3, H: h}, color, 1.5)
		}
	})
}

type notchLyricsKey struct {
	mode    int
	videoID string
	err     string
	text    string
}

const (
	notchLyricsLoading = iota
	notchLyricsError
	notchLyricsSynced
	notchLyricsPlain
)

func (a *app) notchLyrics() {
	l := &a.nowPlaying.lyrics
	white := s.RGB(255, 255, 255)
	notchRegion(a, "the notch's lyrics", func() notchLyricsKey {
		a.t.lyrics.Get()
		switch {
		case l.load.busy() || l.videoID != a.current.Get().VideoID && l.err == "":
			return notchLyricsKey{mode: notchLyricsLoading}
		case l.err != "":
			return notchLyricsKey{mode: notchLyricsError, videoID: l.videoID, err: l.err}
		case len(l.synced) > 0:
			return notchLyricsKey{mode: notchLyricsSynced, videoID: l.videoID}
		}
		return notchLyricsKey{mode: notchLyricsPlain, text: l.text}
	}, func(k notchLyricsKey) {
		switch k.mode {
		case notchLyricsLoading:
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { m3.LoadingIndicatorIn(24, white).Label("Loading lyrics") })
		case notchLyricsError:
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(2)).Children(func() {
				m3.Text(m3.BodySmall, k.err).Style(s.TextColor(white.Alpha(0.65)), s.TextAlign(s.Center), s.MaxLines(2))
				if k.videoID == "" {
					a.trackInteraction(m3.Button(m3.ButtonSpec{Label: "Retry lyrics", Size: m3.ExtraSmall32, Kind: m3.TextOnly, Key: "notch-retry", OnClick: a.on(a.loadLyrics)}), nil)
				}
			})
		case notchLyricsSynced:
			a.notchSyncedLyrics(k.videoID)
		default:
			m3.Text(m3.LabelSmall, "Synced lyrics unavailable").Style(s.TextColor(white.Alpha(0.5)), s.TextAlign(s.Center), s.NoShrink(true))
			scroll := ui.ScrollView().Key("notch-static").TrackScroll(a.notch.scroll()).Style(s.Grow(1), s.MinHeight(0))
			a.trackInteraction(scroll, nil)
			scroll.Children(func() {
				m3.Text(m3.BodySmall, k.text).Style(s.TextColor(white.Alpha(0.85)), s.LineHeight(1.4), s.TextAlign(s.Center))
			})
		}
	})
}

// notchSyncedLyrics shows the line of the position and the one before and
// after it. The lines glide as the position moves on.
func (a *app) notchSyncedLyrics(videoID string) {
	l := &a.nowPlaying.lyrics
	white := s.RGB(255, 255, 255)
	now := ui.NewMemo(func() int {
		a.pos.Get()
		return lyrics.IndexAt(l.synced, a.playbackPosition())
	})
	lines := ui.NewMemoFunc(func() []int {
		i := now.Get()
		return []int{i - 1, i, i + 1}
	}, slices.Equal[[]int])
	motion := s.Of(m3.EffectsSlow.Motion(), s.Enter(s.Y(8)))
	ui.Column().Key(videoID).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Justify(s.Center), s.Gap(6)).Children(func() {
		ui.For(lines, func(i int) int { return i }, func(i int) {
			current := func() bool { return i == now.Get() }
			text := func() string {
				if current() && now.Get() < 0 {
					return "♪"
				}
				if i < 0 || i >= len(l.synced) {
					return " "
				}
				if t := l.synced[i].Text; t != "" {
					return t
				}
				return "♪"
			}
			ui.Box().Key(i).Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), motion,
				s.Height(func() float32 {
					if current() {
						return 38
					}
					return 16
				})).Children(func() {
				ui.Text(text).Style(s.TextAlign(s.Center), s.LineHeight(1.2), s.Width(s.Fill),
					s.FontSize(func() float32 {
						if current() {
							return 14
						}
						return 11
					}),
					s.FontWeight(func() s.Weight {
						if current() {
							return 600
						}
						return 400
					}),
					s.TextColor(func() s.Color {
						if current() {
							return white
						}
						return white.Alpha(0.4)
					}),
					s.MaxLines(func() int {
						if current() {
							return 2
						}
						return 1
					}))
			})
		})
	})
}

func notchSource(source string) {
	if source != "" {
		ui.Text(strings.TrimPrefix(source, "Source: ")).Style(s.FontSize(9), s.FixedLineHeight(12), s.TextColor(s.RGB(255, 255, 255).Alpha(0.35)), s.TextAlign(s.Center), s.SingleLine(true), s.NoShrink(true))
	}
}
