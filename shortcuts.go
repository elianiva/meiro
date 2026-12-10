package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/keymap"
	"github.com/elianiva/meiro/m3"
)

type keyboardState struct {
	keys      *keymap.Map
	recording keymap.Action
	problem   string
	hintDelay time.Duration
}

const hintDelay = 500 * time.Millisecond

func (a *app) keyMap() keymap.Map {
	if a.keyboard.keys == nil {
		m := keymap.New(a.settings.Shortcuts)
		a.keyboard.keys = &m
	}
	return *a.keyboard.keys
}

func (a *app) shortcutsChanged() {
	a.keyboard.keys = nil
	a.keyboard.problem = ""
	a.touch(a.t.keyboard)
	a.saveSettings()
}

func (a *app) setShortcut(action keymap.Action, b keymap.Binding) {
	if keymap.IsDefault(action, b) {
		delete(a.settings.Shortcuts, string(action))
	} else {
		if a.settings.Shortcuts == nil {
			a.settings.Shortcuts = map[string]string{}
		}
		a.settings.Shortcuts[string(action)] = b.String()
	}
	a.shortcutsChanged()
}

func (a *app) resetShortcut(action keymap.Action) {
	delete(a.settings.Shortcuts, string(action))
	a.shortcutsChanged()
}

func (a *app) resetShortcuts() {
	a.settings.Shortcuts = nil
	a.shortcutsChanged()
}

func (a *app) shortcuts() {
	if a.keyboard.recording != "" {
		return
	}
	keys := a.keyMap()
	for _, info := range keymap.Actions {
		playerNotOpen := info.Action == keymap.ClosePlayer && !a.nowPlaying.open.Peek()
		if playerNotOpen {
			continue
		}
		for _, b := range keys.Bindings(info.Action) {
			typed := b.Modifiers() == 0 && b.Key == ui.KeySpace
			ui.Shortcut(b.Modifiers(), b.Key, a.on(func() {
				// Space belongs to a field that takes text.
				if typed && ui.Current().FocusTakesText() {
					return
				}
				a.perform(info.Action)
			}))
		}
	}
}

// reserveSpaceForPlayback has Space play and pause while the focus is
// anywhere in the window and nothing there takes it. The key map is read
// as the key goes down, so changing it needs no rebuild.
func (a *app) reserveSpaceForPlayback(shell ui.Element) {
	shell.OnKey(func(ev ui.KeyEvent) bool {
		if a.keyboard.recording != "" || ev.Key != ui.KeySpace || ev.Mods != 0 || ui.Current().FocusTakesText() {
			return false
		}
		for _, b := range a.keyMap().Bindings(keymap.PlayPause) {
			if b.Key == ui.KeySpace && b.Modifiers() == 0 {
				if !ev.Repeat {
					a.on(func() { a.perform(keymap.PlayPause) })()
				}
				return true
			}
		}
		return false
	})
}

const volumeStep = 5

const (
	playPauseBadgeDrop = -12
	defaultBadgeDrop   = -16
)

func (a *app) perform(action keymap.Action) {
	switch action {
	case keymap.PlayPause:
		a.togglePlay()
	case keymap.Previous:
		a.previous()
	case keymap.Next:
		a.advance()
	case keymap.VolumeUp:
		a.setVolume(a.volume + volumeStep)
		a.saveSettings()
	case keymap.VolumeDown:
		a.setVolume(a.volume - volumeStep)
		a.saveSettings()
	case keymap.Mute:
		a.toggleMute()
		a.saveSettings()
	case keymap.Shuffle:
		a.setShuffle(!a.shuffle.Peek())
	case keymap.Repeat:
		a.cycleRepeat()
	case keymap.Palette:
		a.palette.Open.Set(true)
	case keymap.Search:
		a.searchField.Focus()
		a.navigate(routeSearch)
	case keymap.Home:
		a.navigate(routeHome)
	case keymap.Explore:
		a.navigate(routeExplore)
	case keymap.Library:
		a.navigate(routeLibrary)
	case keymap.Settings:
		a.navigate(routeSettings)
	case keymap.Refresh:
		if r, _ := a.route(); r.refreshable() {
			a.reloadPage()
		}
	case keymap.ClosePlayer:
		a.nowPlaying.closing.Set(true)
	case keymap.ZoomIn:
		a.zoomBy(1)
	case keymap.ZoomOut:
		a.zoomBy(-1)
	case keymap.ResetZoom:
		a.resetZoom()
	}
}

// startRecording has the button of action wait for the keys; the card is
// made anew, and the button takes the focus as it is made.
func (a *app) startRecording(action keymap.Action) {
	a.keyboard.recording, a.keyboard.problem = action, ""
	a.touch(a.t.keyboard)
}

func (a *app) captureKey(action keymap.Action, ev ui.KeyEvent) bool {
	key := ev.Key
	if key == ui.KeyUnknown {
		key = ev.Physical
	}
	switch {
	case key == ui.KeyEscape && ev.Mods == 0:
		a.keyboard.recording, a.keyboard.problem = "", ""
		a.touch(a.t.keyboard)
	case !keymap.Known(key):
	default:
		b := keymap.FromEvent(ev.Mods, key)
		if other, taken := a.keyMap().Conflict(action, b); taken {
			a.keyboard.problem = b.Label(keymap.OS()) + " is already " + keymap.Title(other) + "."
			a.touch(a.t.keyboard)
			break
		}
		a.setShortcut(action, b)
		a.keyboard.recording = ""
	}
	return true
}

func (a *app) keyboardCard() {
	a.settingsCard("Keyboard", m3.IconLyrics, func() {
		region(a, "the keyboard card", func() uint64 { return a.t.keyboard.Get() }, func(uint64) {
			sc := m3.Live()
			keys := a.keyMap()
			ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
				settingLabel("Shortcuts", "Choose a shortcut to change it. Hold "+keymap.CmdLabel(keymap.OS())+" anywhere to see the key over each button.").Style(s.Grow(1))
				m3.Button(m3.ButtonSpec{
					Label: "Reset all", Kind: m3.Outlined, Size: m3.Small40, Key: "shortcuts-reset",
					OnClick: a.on(func() {
						a.keyboard.recording = ""
						a.resetShortcuts()
					}),
				})
			})
			if a.keyboard.problem != "" {
				m3.Text(m3.BodyMedium, a.keyboard.problem).Style(s.TextColor(sc.Error))
			}
			for _, info := range keymap.Actions {
				ui.Row().Key(info.Action).Style(s.Gap(16), s.Align(s.Center)).Children(func() {
					m3.Text(m3.BodyLarge, info.Title).Style(s.TextColor(sc.OnSurface), s.Grow(1))
					recording := a.keyboard.recording == info.Action
					label := keys.Labels(info.Action, keymap.OS())
					kind := m3.Tonal
					if recording {
						label, kind = "Press the new keys…", m3.Filled
					}
					b := m3.Button(m3.ButtonSpec{
						Label: label, Kind: kind, Size: m3.Small40, Key: "key-" + string(info.Action),
						OnClick: a.on(func() { a.startRecording(info.Action) }),
					})
					if recording {
						b.AutoFocus().OnKey(func(ev ui.KeyEvent) bool {
							took := false
							a.on(func() { took = a.captureKey(info.Action, ev) })()
							return took
						})
					}
					if _, changed := a.settings.Shortcuts[string(info.Action)]; changed {
						m3.IconButton(m3.IconButtonSpec{
							Icon: m3.IconRefresh, Label: "Reset " + info.Title, Size: m3.ExtraSmall32, Key: "reset-" + string(info.Action),
							OnClick: a.on(func() {
								a.keyboard.recording = ""
								a.resetShortcut(info.Action)
							}),
						})
					}
				})
			}
		})
	})
}

var glyphIcons = map[keymap.Glyph]*ui.SVG{
	keymap.GlyphLeft: m3.IconArrowBack, keymap.GlyphRight: m3.IconArrowForward,
	keymap.GlyphUp: m3.IconArrowUp, keymap.GlyphDown: m3.IconArrowDown,
	keymap.GlyphShift: m3.IconShift, keymap.GlyphSpace: m3.IconSpaceBar, keymap.GlyphEnter: m3.IconKeyReturn,
}

func (a *app) hintParts(actions ...keymap.Action) []m3.KeyPart {
	keys := a.keyMap()
	var parts []m3.KeyPart
	for _, action := range actions {
		b, ok := keys.Primary(action)
		if !ok {
			continue
		}
		for _, p := range b.HintParts(keymap.OS()) {
			parts = append(parts, m3.KeyPart{Text: p.Text, Icon: glyphIcons[p.Glyph]})
		}
	}
	return parts
}

// hinted is build with the shortcut badge of actions over it while a.hints
// shows (Ctrl or Cmd held): made anew each time the badge appears, so it
// shows the keys as they are then.
func (a *app) hinted(build func(), actions ...keymap.Action) ui.Element {
	return ui.Row().Key(actions[0]).Style(s.NoShrink(true)).Children(func() {
		build()
		ui.Show(a.hints, func() {
			parts := a.hintParts(actions...)
			if len(parts) == 0 {
				return
			}
			at := ui.Box().Style(s.Position(s.Absolute)).PassThrough(true)
			if actions[0] == keymap.Search {
				at.Style(s.Top(13), s.Right(16))
			} else {
				drop := float32(defaultBadgeDrop)
				if actions[0] == keymap.PlayPause {
					drop = playPauseBadgeDrop
				}
				at.Style(s.Left(0), s.Right(0), s.Bottom(drop), s.Align(s.Center), s.Justify(s.Center))
			}
			at.Children(func() { m3.KeyBadge(parts...) })
		})
	})
}
