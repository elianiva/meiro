package main

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/keymap"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

// remade makes the element that build gives anew when key changes, for the
// m3 buttons that take their look from a spec made once. The keyboard focus
// goes on to the new element.
func remade[K comparable](a *app, where string, key func() K, build func(K) ui.Element) {
	focused := false
	region(a, where, key, func(k K) {
		el := build(k)
		el.OnFocus(func(in bool) { focused = in })
		if focused {
			el.Focus()
		}
	})
}

func (a *app) transport(size float32, gap float32) {
	small := m3.IconButtonSpec{Size: m3.Small40}
	// The buttons follow the playback in place: they are never made again,
	// so their springs and the keyboard focus stay.
	shuffle := derive(func() bool { return a.shuffle }, a.t.playback)
	repeat := derive(func() repeatMode { return a.repeat }, a.t.playback)
	loading := derive(func() bool { return a.loading() }, a.t.playback)
	playing := derive(func() bool { return a.player.Playing() && !a.loading() }, a.t.playback)
	ui.Row().Style(s.Gap(gap), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
		a.hinted(func() {
			spec := small
			spec.Icon, spec.Label, spec.Toggle, spec.Key = m3.IconShuffle, "Shuffle", true, "shuffle"
			spec.SelectedFunc = shuffle.Get
			spec.OnClick = a.on(func() { a.setShuffle(!a.shuffle) })
			m3.IconButton(spec)
		}, keymap.Shuffle)
		a.hinted(func() {
			spec := small
			spec.Icon, spec.Label, spec.Key = m3.IconPrevious, "Previous", "previous"
			spec.OnClick = a.on(a.previous)
			m3.IconButton(spec)
		}, keymap.Previous)
		a.hinted(func() {
			m3.IconButton(m3.IconButtonSpec{
				IconFunc: func() *ui.SVG {
					if playing.Get() {
						return m3.IconPause
					}
					return m3.IconPlay
				},
				LabelFunc: func() string {
					switch {
					case loading.Get():
						return "Loading"
					case playing.Get():
						return "Pause"
					}
					return "Play"
				},
				Kind: m3.FilledIcon, Dimension: size, Morph: true, Key: "play-pause",
				SelectedFunc: playing.Get, LoadingFunc: loading.Get,
				OnClick: a.on(a.togglePlay),
			})
		}, keymap.PlayPause)
		a.hinted(func() {
			spec := small
			spec.Icon, spec.Label, spec.Key = m3.IconNext, "Next", "next"
			spec.OnClick = a.on(a.advance)
			m3.IconButton(spec)
		}, keymap.Next)
		a.hinted(func() {
			spec := small
			spec.IconFunc = func() *ui.SVG {
				if repeat.Get() == repeatTrack {
					return m3.IconRepeatOne
				}
				return m3.IconRepeat
			}
			spec.Label, spec.Toggle, spec.Key = "Repeat", true, "repeat"
			spec.SelectedFunc = func() bool { return repeat.Get() != repeatOff }
			spec.OnClick = a.on(a.cycleRepeat)
			m3.IconButton(spec)
		}, keymap.Repeat)
	})
}

func clockAt(seconds float64) string { return clock(time.Duration(seconds * float64(time.Second))) }

// scrubberKey is what decides the structure of the scrubber: the track's
// length, and how the slider looks.
type scrubberKey struct {
	total        time.Duration
	wavy, waving bool
}

// scrubber is the position slider. a.pos is bound to it: the ticks of the
// player change nothing but the signal, and a seek happens as the slider is
// let go, or as the keys move it.
func (a *app) scrubber() {
	sc := m3.Of().Scheme
	muted := s.TextColor(sc.OnSurfaceVariant)
	ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		m3.LabelMedium.Style(ui.Text(func() string {
			if a.t.playback.Get(); a.total <= 0 {
				return clock(0)
			}
			return clockAt(min(a.pos.Get(), a.total.Seconds()))
		}), false).Style(s.MinWidth(40), s.NoWrap(true), s.TextAlign(s.End), s.Shrink(0), muted, s.FontFeatures("tnum"))
		remade(a, "scrubber", func() scrubberKey {
			a.t.playback.Get()
			a.t.settings.Get()
			return scrubberKey{a.total, a.settings.WavyProgress, a.player.Playing()}
		}, func(k scrubberKey) ui.Element {
			known := k.total > 0
			total := k.total.Seconds()
			position := a.pos
			if known {
				a.scrub = min(a.scrub, total)
			} else {
				total, position = 1, ui.NewSignal(0.0)
			}
			slider := m3.Slider(position, 0, total, m3.SliderSpec{
				Label: "Position", Key: "scrubber", Wavy: k.wavy, Waving: k.waving, Disabled: !known,
			})
			if known {
				slider.OnPointer(func(ev ui.PointerEvent) {
					switch ev.Kind {
					case ui.PointerPress:
						a.scrubbing = true
					case ui.PointerRelease, ui.PointerCancel:
						if !a.scrubbing {
							return
						}
						a.scrubbing = false
						a.scrub = a.pos.Peek()
						a.seek(time.Duration(a.scrub * float64(time.Second)))
						a.sync()
					case ui.PointerMove:
					}
				})
				first := true
				ui.Watch(a.pos.Get, func(v, _ float64) {
					if first { // the value it is made with is not a change by the user
						first = false
						return
					}
					switch {
					case a.scrubbing:
						a.scrub = v
					case v != a.scrub:
						a.scrub = v
						a.seek(time.Duration(v * float64(time.Second)))
						a.sync()
					}
				})
			}
			return slider
		})
		m3.LabelMedium.Style(ui.Text(derive(func() string { return clock(a.total) }, a.t.playback)), false).
			Style(s.MinWidth(40), s.NoWrap(true), s.Shrink(0), muted, s.FontFeatures("tnum"))
	})
}

func (a *app) volumeIcon() *ui.SVG {
	icon := m3.IconVolumeUp
	switch v := a.vol.Get(); {
	case v == 0:
		icon = m3.IconVolumeOff
	case v < 45:
		icon = m3.IconVolumeDown
	}
	return icon
}

func (a *app) muteButton() ui.Element {
	return m3.IconButton(m3.IconButtonSpec{IconFunc: a.volumeIcon, Label: "Mute", Key: "mute", OnClick: a.on(a.toggleMute)})
}

// volumeSlider is the volume slider. It writes a.vol; the player follows
// it, and the setting is saved as the slider is let go, or as the keys
// change it.
func (a *app) volumeSlider(vertical bool) ui.Element {
	slider := m3.Slider(a.vol, 0, 100, m3.SliderSpec{Label: "Volume", Key: "volume", Vertical: vertical})
	held := false
	slider.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			held = true
		case ui.PointerRelease, ui.PointerCancel:
			if held {
				held = false
				a.saveSettings()
			}
		case ui.PointerMove:
		}
	})
	ui.Watch(a.vol.Get, func(v, _ float64) {
		if v == a.volume {
			return
		}
		a.setVolume(v)
		if !held {
			a.saveSettings()
		}
		a.sync()
	})
	return slider
}

func (a *app) volumeControl(sliderWidth float32) {
	ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		a.hinted(func() {
			a.muteButton()
		}, keymap.Mute)
		if sliderWidth <= 0 {
			return
		}
		a.hinted(func() {
			ui.Row().Style(s.Width(sliderWidth)).Children(func() {
				a.volumeSlider(false)
			})
		}, keymap.VolumeUp, keymap.VolumeDown)
	})
}

// compactVolumeControl is the mute button with the volume slider in a popup
// that shows while the pointer or the keyboard focus is on the button or
// the popup.
func (a *app) compactVolumeControl() {
	sc := m3.Of().Scheme
	ui.Row().Style(s.NoShrink(true)).Children(func() {
		open := ui.NewSignal(false)
		anchorIn, panelIn, sliderFocus := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
		var anchor ui.Element
		a.hinted(func() { anchor = a.muteButton() }, keymap.Mute)
		anchorFocus := ui.NewSignal(false)
		keep := func() bool {
			return anchorIn.Peek() || anchorFocus.Peek() || panelIn.Peek() || sliderFocus.Peek()
		}
		// The popup shows while the pointer or the keyboard focus is on the
		// button, the popup or its slider, and goes in the frame in which none
		// is (once the events of the frame have all been told).
		check := ui.OnFrame(func(ui.Frame) bool {
			open.Set(keep())
			return false
		})
		check.Stop()
		follow := func(sig *ui.Signal[bool]) func(bool) {
			return func(in bool) {
				sig.Set(in)
				if in {
					open.Set(true)
				} else {
					check.Start()
				}
			}
		}
		ui.Watch(open.Get, func(o, _ bool) {
			if a.nowPlaying.volumePopup != o {
				a.nowPlaying.volumePopup = o
				a.sync()
			}
		})
		anchor.OnHover(follow(anchorIn))
		ui.Watch(anchor.FocusVisible, func(v, _ bool) { follow(anchorFocus)(v) })
		ui.PopoverBase(anchor, open, func(panel ui.Element) {
			panel.Key("volume-popup").Style(s.Width(64), s.Padding(8), s.Radius(m3.Large), s.Margin(0), s.Background(sc.SurfaceContainerHigh))
			m3.Elevation(panel, 3)
			panel.OnHover(follow(panelIn))
			a.hinted(func() {
				ui.Column().Style(s.Width(48), s.Height(128), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					slider := a.volumeSlider(true)
					ui.Watch(slider.FocusVisible, func(v, _ bool) { follow(sliderFocus)(v) })
					ui.OnCleanup(func() { sliderFocus.Set(false) })
				})
			}, keymap.VolumeUp, keymap.VolumeDown)
		})
	})
}

func speedLabel(speed float64) string {
	return strconv.FormatFloat(speed, 'f', -1, 64) + "×"
}

// speedButton is the button with the playback speed menu. It is made anew
// when the speed changes, as its label says it.
func (a *app) speedButton(key string) {
	speed := derive(func() float64 { return a.speedFor(a.current) }, a.t.playback, a.t.settings)
	open, choices := ui.NewSignal(false), ui.NewSignal(false)
	ui.Watch(open.Get, func(o, _ bool) {
		switch {
		case o:
			a.nowPlaying.speedMenu = key
		case a.nowPlaying.speedMenu == key:
			a.nowPlaying.speedMenu = ""
		}
		if !o {
			choices.Set(false)
		}
		a.sync()
	})
	remade(a, key, speed.Get, func(speed float64) ui.Element {
		anchor := m3.IconButton(m3.IconButtonSpec{
			Icon: m3.IconMore, Label: "Playback speed: " + speedLabel(speed), Key: key,
			OnClick: func() {
				choices.Set(false)
				open.Set(!open.Peek())
			},
		})
		m3.Menu(anchor, open, 232, func() {
			ui.Show(choices, func() { a.speedChoices(key, speed, open, choices) }, func() { a.speedMenuRow(key, speed, open, choices) })
		})
		return anchor
	})
}

// menuRow is a row of the speed menu.
func menuRow(key string, height float32, role ui.AccessRole) ui.Element {
	sc := m3.Of().Scheme
	row := ui.ButtonBase().Key(key)
	row.Style(s.Height(height), s.PaddingX(12), s.Gap(12), s.Align(s.Center), s.Radius(m3.Medium), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color { return m3.StateFill(s.Transparent, sc.OnSurface, false, false, row.FocusVisible()) }),
		s.Hover(s.Background(m3.StateFill(s.Transparent, sc.OnSurface, true, false, false))),
		s.Pressed(s.Background(m3.StateFill(s.Transparent, sc.OnSurface, false, true, false)))).Role(role)
	return row
}

func (a *app) speedMenuRow(key string, speed float64, open, choices *ui.Signal[bool]) {
	sc := m3.Of().Scheme
	row := menuRow(key+"-choices", 48, ui.RoleMenuItem).Label("Playback speed").OnClick(func() { choices.Set(true) })
	row.Children(func() {
		m3.LabelLarge.Style(ui.Text("Playback speed"), false).Style(s.Grow(1), s.SingleLine(true), s.TextColor(sc.OnSurface))
		m3.Text(m3.LabelMedium, speedLabel(speed)).Style(s.TextColor(sc.OnSurfaceVariant))
		ui.Icon(m3.IconChevronRight).Style(s.FontSize(20), s.TextColor(sc.OnSurfaceVariant))
	})
	details := menuRow(key+"-details", 48, ui.RoleMenuItem).Label("Playback details").OnClick(a.on(func() {
		a.nerd = &nerdState{open: true}
		open.Set(false)
	}))
	details.Children(func() {
		m3.LabelLarge.Style(ui.Text("Playback details"), false).Style(s.Grow(1), s.SingleLine(true), s.TextColor(sc.OnSurface))
	})
}

func (a *app) speedChoices(key string, speed float64, open, choices *ui.Signal[bool]) {
	sc := m3.Of().Scheme
	ui.Row().Style(s.Height(48), s.Gap(4), s.Align(s.Center)).Children(func() {
		m3.IconButton(m3.IconButtonSpec{
			Icon: m3.IconChevronLeft, Label: "Back to the player menu", Size: m3.Small40, Key: key + "-back",
			OnClick: func() { choices.Set(false) },
		})
		m3.EmphasizedText(m3.LabelLarge, "Playback speed").Style(s.TextColor(sc.OnSurface))
	})
	for _, choice := range playbackSpeeds {
		label := speedLabel(choice)
		if choice == 1 {
			label = "Normal"
		}
		row := menuRow("speed-"+label, 36, ui.RoleMenuItemRadio).Label(label).Checked(choice == speed).OnClick(a.on(func() {
			open.Set(false)
			a.setSpeed(choice)
		}))
		row.Children(func() {
			if choice == speed {
				ui.Icon(m3.IconCheck).Style(s.FontSize(22), s.TextColor(sc.Primary))
			} else {
				ui.Box().Style(s.Width(22), s.Height(22))
			}
			m3.Text(m3.BodyLarge, label).Style(s.Grow(1), s.SingleLine(true), s.TextColor(sc.OnSurface))
		})
	}
}

type bylineKey struct {
	videoID, artist, subtitle string
	byline                    *youtube.TrackByline
}

func (a *app) playerByline() []youtube.BylinePart {
	key := bylineKey{a.current.VideoID, a.current.Artist, a.current.Subtitle, a.current.Byline}
	if key != a.bylineFor || a.bylineParts == nil {
		a.bylineFor, a.bylineParts = key, a.current.PlayerByline()
	}
	return a.bylineParts
}

// lineKey is what decides the structure of the line under the title: links
// of the artist and the album, or one plain line.
type lineKey struct {
	rich bool
	by   bylineKey
}

func (a *app) trackLine(title, subtitle m3.Role, links bool) ui.Element {
	sc := m3.Of().Scheme
	name := derive(func() string { return a.current.Title }, a.t.playback)
	line := derive(func() string {
		if a.playErr != "" {
			return firstLine(a.playErr)
		}
		return a.current.Subtitle
	}, a.t.playback)
	return ui.Column().Style(s.Gap(1), s.MinWidth(0)).Children(func() {
		title.Style(ui.Text(name), true).Style(s.SingleLine(true), s.TextColor(sc.OnSurface)).ContentTransition(ui.ContentTransition{})
		region(a, "the track line", func() lineKey {
			a.t.playback.Get()
			if links && a.playErr == "" {
				return lineKey{true, bylineKey{a.current.VideoID, a.current.Artist, a.current.Subtitle, a.current.Byline}}
			}
			return lineKey{}
		}, func(k lineKey) {
			if !k.rich {
				subtitle.Style(ui.Text(line), false).Style(s.SingleLine(true), s.TextColor(func() s.Color {
					if a.t.playback.Get(); a.playErr != "" {
						return a.scheme().Error
					}
					return a.scheme().OnSurfaceVariant
				})).ContentTransition(ui.ContentTransition{})
				return
			}
			parts := a.playerByline()
			closing := derive(func() bool { return a.nowPlaying.closing }, a.t.panel)
			subtitle.Style(ui.RichText(func() {
				for i, part := range parts {
					if !part.Target().Opens() {
						ui.Text(part.Text).Key(i)
						continue
					}
					link := ui.Link(part.Text, "").Key(i).Style(s.TextColor(sc.OnSurfaceVariant)).Disabled(closing)
					label := "Go to artist: "
					if part.Target().Kind == youtube.TargetAlbum {
						label = "Go to album: "
					}
					link.Label(label + part.Text).Tooltip(label + part.Text)
					link.OnClick(a.on(func() { a.openPlayerLink(part) }))
				}
			}).Key(k.by.videoID), false).Style(s.MaxLines(2), s.TextColor(sc.OnSurfaceVariant))
		})
	})
}

func (a *app) openPlayerLink(part youtube.BylinePart) {
	if a.nowPlaying.open {
		a.nowPlaying.navigateTo = part
		a.nowPlaying.navigateToSet = true
		a.nowPlaying.closing = true
		return
	}
	a.openTarget(part.Target(), detail{title: part.Text})
}

// barLayout is how wide the window is, in the steps the bar changes at.
type barLayout struct{ wide, roomy bool }

// slideIn is the spring the player bar slides in with.
var slideIn = ui.Animation{Spring: ui.SpringOptions{Mass: 1, Stiffness: 380, Damping: 2 * 0.8 * 19.493589}}

func (a *app) playerBar() {
	c := ui.Current()
	sc := m3.Of().Scheme
	size := c.Size()
	layout := ui.NewMemo(func() barLayout {
		w := size.Get().Width
		return barLayout{wide: w > 1180, roomy: w > 800}
	})
	bar := ui.Row().Key("player").Style(s.Position(s.Absolute), s.Left(playerGutter), s.Right(playerGutter), s.Bottom(playerGutter), s.Height(playerHeight), s.Padding(10, 20, 10, 12), s.Gap(16), s.Align(s.Center), s.Radius(m3.ExtraLarge), s.Background(sc.SurfaceContainerHigh),
		s.Enter(s.Y(48)), ui.Animate(&ui.Transition{Animation: slideIn, Pose: true, Position: true}))
	m3.Elevation(bar, 3)
	bar.Children(func() {
		region(a, "the player bar contents", layout.Get, func(l barLayout) {
			info := ui.ButtonBase().Key("player-info")
			info.Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(14), s.Align(s.Center), s.Radius(m3.Large), s.Padding(0, 8, 0, 0),
				s.Cursor(s.CursorPointer),
				s.Background(func() s.Color { return m3.StateFill(s.Transparent, sc.OnSurface, false, false, info.FocusVisible()) }),
				s.Hover(s.Background(m3.StateFill(s.Transparent, sc.OnSurface, true, false, false))),
				s.Pressed(s.Background(m3.StateFill(s.Transparent, sc.OnSurface, false, true, false)))).
				Label("Open the player")
			info.Children(func() {
				region(a, "the player cover", func() bool { a.t.playback.Get(); return a.current.IsVideo() }, func(video bool) {
					a.playerArtworkOf(&a.playerCover, func() string { a.t.playback.Get(); return a.current.Thumbnail }, playerArt, 64, m3.Large, func() {
						if video {
							m3.VideoBadge(64)
						}
					})
				})
				a.trackLine(m3.TitleSmall, m3.BodySmall, true).Style(s.Grow(1))
			})
			info.OnClick(a.on(func() {
				a.nowPlaying.open, a.nowPlaying.closing = true, false
				a.loadPanel()
			}))

			transportGrow := float32(2)
			if !l.roomy {
				transportGrow = 1
			}
			ui.Column().Style(s.Grow(transportGrow), s.Basis(0), s.MinWidth(220), s.MaxWidth(580), s.Gap(0)).Children(func() {
				a.transport(48, 4)
				a.scrubber()
			})

			end := ui.Row().Style(s.Justify(s.End), s.Align(s.Center), s.Gap(8))
			if l.roomy {
				end.Style(s.Grow(1), s.Basis(0))
			} else {
				end.Style(s.Shrink(0))
			}
			end.Children(func() {
				if l.wide {
					a.volumeControl(108)
				} else {
					a.compactVolumeControl()
				}
				a.speedButton("bar-speed")
				m3.IconButton(m3.IconButtonSpec{Icon: m3.IconQueue, Label: "Up next", Key: "bar-queue", OnClick: a.on(func() { a.openPlayer(tabQueue, true) })})
				m3.IconButton(m3.IconButtonSpec{Icon: m3.IconExpandLess, Label: "Open the player", Key: "bar-expand", OnClick: a.on(func() { a.openPlayer(a.nowPlaying.tab, false) })})
			})
		})
	})
}

// coverKey is what decides the cover shown: the picture and the badge.
type coverKey struct {
	thumb string
	video bool
}
