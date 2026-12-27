package main

import (
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/keymap"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/player"
)

var swatches = []struct{ name, hex string }{
	{"Violet", "#6750a4"},
	{"Indigo", "#4c5ed6"},
	{"Blue", "#1b6ef3"},
	{"Sky", "#0288d1"},
	{"Teal", "#00897b"},
	{"Green", "#2e8b3a"},
	{"Lime", "#7a9a00"},
	{"Amber", "#d99a00"},
	{"Orange", "#e0620d"},
	{"Red", "#d6323a"},
	{"Rose", "#d81b78"},
	{"Orchid", "#a73fc0"},
}

type settingsRow struct {
	key     string
	heading string
	search  string
	card    func(a *app)
}

// settingsSearchState is the search field of the settings page: the query
// and whether the bar is open are signals, so the text survives the top
// bar being made anew. field is the text field, kept for focusing.
type settingsSearchState struct {
	query *ui.Signal[string]
	open  *ui.Signal[bool]
	field ui.Element
}

func newSettingsSearch() settingsSearchState {
	return settingsSearchState{query: ui.NewSignal(""), open: ui.NewSignal(false)}
}

var settingsRows = []settingsRow{
	{key: "h-account", heading: "Account"},
	{key: "account", search: "sign in profile account session", card: (*app).accountCard},
	{key: "lastfm", search: "last.fm scrobbling music service", card: (*app).lastFMCard},
	{key: "listenbrainz", search: "listenbrainz scrobbling music service token server self-hosted koito", card: (*app).listenBrainzCard},

	{key: "h-look", heading: "Appearance and sound"},
	{key: "appearance", search: "theme appearance system light dark colour color colours colors violet indigo blue sky teal green lime amber orange red rose orchid hue palette tonal spot vibrant expressive neutral monochrome artwork dynamic matugen source wavy progress wave flat bar change icon app icon circle squircle white", card: (*app).appearanceCard},
	{key: "sound", search: "sound audio normalize loudness logarithmic equaliser volume", card: (*app).soundCard},

	{key: "h-playback", heading: "Playback"},
	{key: "playback", search: "auto skip disliked songs thumbs down premium account bitrate quality cookies yt-dlp authenticated", card: (*app).playbackCard},
	{key: "crossfade", search: "crossfade fade transition gap between tracks songs seconds", card: (*app).crossfadeCard},
	{key: "blocked", search: "block blocked artists hide skip mute unblock songs", card: (*app).blockedArtistsCard},
	{key: "ai", search: "ai artificial intelligence generated exclude skip filter songs", card: (*app).aiFilterCard},

	{key: "h-system", heading: "System"},
	{key: "desktop", search: "desktop linux notifications mcp ai agent control discord rich presence activity status tray icon wordmark o mark low key subtle notch macbook lyrics", card: (*app).desktopCard},
	{key: "keyboard", search: "keyboard shortcuts keys", card: (*app).keyboardCard},

	{key: "h-data", heading: "Storage and privacy"},
	{key: "cache", search: "storage cache playback downloads", card: (*app).playbackCacheCard},
	{key: "privacy", search: "privacy telemetry analytics ping anonymous crash reports data sentry posthog", card: (*app).privacyCard},
	{key: "history", search: "privacy history listening plays", card: (*app).historyCard},

	{key: "h-about", heading: "About and support"},
	{key: "updates", search: "about updates version", card: (*app).updatesCard},
	{key: "support", search: "support donate donation tip coffee ko-fi kofi", card: (*app).supportCard},
	{key: "tools", search: "support tools", card: (*app).toolsCard},
	{key: "report", search: "support report problem bug", card: (*app).reportCard},
	{key: "logs", search: "logs folder diagnostics", card: (*app).logsCard},
}

func settingsRowsFor(query string) []settingsRow {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return settingsRows
	}
	var filtered []settingsRow
	for start := 0; start < len(settingsRows); {
		heading := settingsRows[start]
		end := start + 1
		for end < len(settingsRows) && settingsRows[end].heading == "" {
			end++
		}
		sectionMatches := strings.Contains(strings.ToLower(heading.heading), query)
		var matchingCards []settingsRow
		for _, row := range settingsRows[start+1 : end] {
			if sectionMatches || strings.Contains(row.search, query) {
				matchingCards = append(matchingCards, row)
			}
		}
		if len(matchingCards) > 0 {
			filtered = append(filtered, heading)
			filtered = append(filtered, matchingCards...)
		}
		start = end
	}
	return filtered
}

// settingSignal is a signal for a control that shows one setting: it starts
// at get(), follows get again whenever one of the topics (the settings by
// default) is touched, and runs set, as a handler does, when the user
// changes it. The control stays mounted as the setting changes.
func settingSignal[T comparable](a *app, get func() T, set func(T), topics ...*topic) *ui.Signal[T] {
	if len(topics) == 0 {
		topics = []*topic{a.t.settings}
	}
	sig := ui.NewSignal(get())
	ui.Watch(func() T {
		for _, t := range topics {
			t.Get()
		}
		return get()
	}, func(v, _ T) { sig.Set(v) })
	ui.Watch(sig.Get, func(v, _ T) {
		if v == get() {
			return
		}
		a.on(func() {
			set(v)
			sig.Set(get())
		})()
	})
	return sig
}

func (a *app) settingsSearchBar() {
	const buttonWidth, maxWidth = float32(40), float32(520)
	st := &a.settingsSearch
	open := st.open
	grown := m3.Animate(func() float32 {
		if open.Get() {
			return 1
		}
		return 0
	}, m3.SpatialFast)
	closed := func() bool { return !open.Get() && grown.Get() < 0.02 }
	control := ui.Row().Key("settings-search").Style(s.Width(maxWidth), s.MinWidth(0), s.Shrink(1),
		s.MaxWidth(func() float32 {
			if closed() {
				return buttonWidth
			}
			return buttonWidth + (maxWidth-buttonWidth)*min(max(grown.Get(), 0), 1)
		}))
	control.Children(func() {
		ui.Show(closed, func() {
			m3.IconButton(m3.IconButtonSpec{
				Icon: m3.IconSearch, Label: "Search settings", Kind: m3.StandardIcon,
				Size: m3.Small40, Key: "settings-search-open", Container: searchTint(),
				OnClick: func() {
					open.Set(true)
					ui.Flush()
					st.field.Focus()
				},
			})
		}, func() {
			toTop := func() { a.page.Peek().scroll.ScrollTo(0, 0) }
			m3.SearchBar(m3.SearchSpec{
				Value:       st.query,
				Placeholder: "Search settings",
				Key:         "settings-search-bar",
				Focus:       &st.field,
				MaxWidth:    maxWidth,
				Container:   searchTint(),
				Dismiss:     true,
				OnChange:    toTop,
				OnClear:     toTop,
				OnDismiss:   a.closeSettingsSearch,
			})
		})
	})
}

func (a *app) closeSettingsSearch() {
	a.settingsSearch.query.Set("")
	a.settingsSearch.open.Set(false)
}

func (a *app) settingsPage() {
	p := a.page.Peek()
	rows := ui.NewMemoFunc(func() []settingsRow { return settingsRowsFor(a.settingsSearch.query.Get()) },
		func(x, y []settingsRow) bool {
			return slices.EqualFunc(x, y, func(l, r settingsRow) bool { return l.key == r.key })
		})
	empty := ui.NewMemo(func() bool { return len(rows.Get()) == 0 })
	bottom := derive(func() float32 { return a.clearance() - 16 })
	ui.Show(empty, func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			a.message(m3.IconSearch, "No settings found", "Try another search.", "", nil)
		})
	}, func() {
		ui.List(rows, func(row settingsRow) string { return row.key }, func(row settingsRow, lr ui.ListRow) {
			if row.card == nil {
				top := func() float32 {
					if lr.Index() == 0 {
						return 0
					}
					return 16
				}
				ui.Row().Style(s.Width(s.Fill), s.PaddingTop(top), s.PaddingX(pageGutter), s.PaddingBottom(12)).Children(func() {
					m3.EmphasizedText(m3.TitleMedium, row.heading).Style(s.TextColor(m3.Live().Primary))
				})
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, pageGutter, 16)).Children(func() {
				row.card(a)
			})
		}).TrackScroll(p.scroll).Style(s.Grow(1), s.PaddingBottom(bottom))
	})
}

func (a *app) settingsCard(title string, icon *ui.SVG, build func()) {
	sc := m3.Live()
	ui.Column().Style(s.Padding(24), s.Gap(22), s.Radius(m3.ExtraLarge), s.Background(sc.SurfaceContainerLow)).Children(func() {
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Icon(icon).Style(s.FontSize(24), s.TextColor(sc.Primary))
			m3.EmphasizedText(m3.TitleLarge, title)
		})
		build()
	})
}

func settingLabel(title, body string) ui.Element {
	sc := m3.Live()
	return ui.Column().Style(s.Gap(2), s.MinWidth(0)).Children(func() {
		m3.EmphasizedText(m3.TitleMedium, title)
		if body != "" {
			m3.Text(m3.BodyMedium, body).Style(s.TextColor(sc.OnSurfaceVariant))
		}
	})
}

// settingRow is the row of a setting: its label, and the control after it.
func settingRow(title, body string, control func()) {
	ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
		settingLabel(title, body).Style(s.Grow(1))
		control()
	})
}

// settingSwitchRow is a settingRow with a switch on sig.
func settingSwitchRow(title, body, label string, sig *ui.Signal[bool]) {
	settingRow(title, body, func() { m3.Switch(sig, label) })
}

// boundText is a role's text that follows text, in color.
func boundText(role m3.Role, text func() string, color m3.Source) ui.Element {
	return role.Style(ui.Text(text), false).Style(s.TextColor(color))
}

func (a *app) appearanceCard() {
	sc := m3.Live()
	th := a.th.Peek()
	mode := settingSignal(a, func() int { return int(a.th.Peek().Mode) }, func(v int) {
		a.settings.SetMode(m3.Modes()[v])
		a.saveSettings()
	})
	source := settingSignal(a, func() int {
		switch {
		case a.settings.Matugen:
			return 2
		case a.settings.Dynamic:
			return 1
		}
		return 0
	}, func(v int) {
		a.settings.Dynamic, a.settings.Matugen = v == 1, v == 2
		a.saveSettings()
	})
	wavy := settingSignal(a, func() bool { return a.settings.WavyProgress }, func(on bool) {
		a.settings.WavyProgress = on
		a.saveSettings()
	})
	a.settingsCard("Appearance", m3.IconPalette, func() {
		settingRow("Theme", "Follow the desktop, or stay light or dark.", func() {
			m3.ButtonGroup("mode", mode, []string{"System", "Light", "Dark"})
		})

		ui.Row().Style(s.Gap(16), s.Align(s.Center), s.Wrap(true)).Children(func() {
			settingLabel("Colour source", "").Style(s.Grow(1))
			m3.ButtonGroup("colour-source", source, []string{"Fixed", "Artwork", "Matugen"})
		})

		type sourceKey struct{ dynamic, matugen, waiting bool }
		region(a, "the colour settings", func() sourceKey {
			a.t.settings.Get()
			return sourceKey{a.settings.Dynamic, a.settings.Matugen, a.settings.Matugen && a.colors == nil}
		}, func(k sourceKey) {
			if k.waiting {
				m3.Text(m3.BodyMedium, "Waiting for colors.json from matugen.").Style(s.TextColor(sc.OnSurfaceVariant))
			}
			if !k.dynamic && !k.matugen {
				ui.Column().Style(s.Gap(14)).Children(func() {
					settingLabel("Colour", "Every colour in the app grows from this one.")
					ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
						for _, swatch := range swatches {
							a.swatch(swatch.name, swatch.hex)
						}
					})
					ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
						m3.Text(m3.LabelLarge, "Hue").Style(s.TextColor(sc.OnSurfaceVariant), s.Width(36), s.Shrink(0))
						a.hueSlider(th)
					})
				})
			}
			if !k.matugen {
				ui.Column().Style(s.Gap(14)).Children(func() {
					settingLabel("Palette", "How boldly the colour is used.")
					ui.Row().Style(s.Gap(12), s.Wrap(true)).Children(func() {
						for _, style := range m3.Styles() {
							a.styleTile(style)
						}
					})
				})
			}
		})

		// The bar that shows the position in a track: a wave that travels, or
		// a flat line for those who would rather it kept still.
		settingSwitchRow("Wavy progress bar", "Draw the position slider as a wave that moves while music plays. Turn it off for a flat bar.",
			"Use wavy progress bar", wavy)

		ui.Column().Style(s.Gap(14)).Children(func() {
			settingLabel("Change icon", "Choose the icon used across Meiro.")
			ui.Row().Style(s.Gap(12), s.Wrap(true)).Children(func() {
				for _, opt := range appIcons {
					a.appIconTile(opt)
				}
			})
		})

		ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
			settingLabel("Zoom", "Make everything larger or smaller.").Style(s.Grow(1))
			zoom := func() int { a.t.settings.Get(); return a.settings.Zoom }
			ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
				a.hinted(func() {
					m3.IconButton(m3.IconButtonSpec{
						Icon: m3.IconRemove, Label: "Zoom out", Kind: m3.StandardIcon, Size: m3.Small40,
						Key: "zoom-out", Off: func() bool { return zoom() <= settings.MinZoom }, OnClick: a.on(func() { a.zoomBy(-1) }),
					})
				}, keymap.ZoomOut)
				m3.TitleMedium.Style(ui.Text(func() string { return strconv.Itoa(zoom()) + "%" }), true).Style(s.Width(64), s.TextAlign(s.Center), s.TextColor(sc.OnSurface))
				a.hinted(func() {
					m3.IconButton(m3.IconButtonSpec{
						Icon: m3.IconAdd, Label: "Zoom in", Kind: m3.StandardIcon, Size: m3.Small40,
						Key: "zoom-in", Off: func() bool { return zoom() >= settings.MaxZoom }, OnClick: a.on(func() { a.zoomBy(1) }),
					})
				}, keymap.ZoomIn)
			})
		})
	})
}

// hueSlider is the slider of the seed colour's hue. The colour is applied
// as the slider moves, and the slider stays mounted while the theme follows.
func (a *app) hueSlider(th *m3.Theme) {
	hue, _ := m3.HueOf(th.Seed)
	value := ui.NewSignal(hue)
	seedHue := func() (float64, bool) {
		c, ok := settings.ParseSeed(a.settings.Seed)
		if !ok {
			return 0, false
		}
		h, _ := m3.HueOf(c)
		return h, true
	}
	first := true
	ui.Watch(value.Get, func(v, _ float64) {
		if first {
			first = false
			return
		}
		if h, ok := seedHue(); ok && h == v && !a.settings.Dynamic && !a.settings.Matugen {
			return
		}
		a.on(func() {
			a.settings.Seed, a.settings.Dynamic, a.settings.Matugen = settings.SeedHex(m3.FromHue(v)), false, false
			a.saveSettings()
		})()
	})
	// A colour chosen elsewhere (a swatch) moves the slider to it.
	ui.Watch(func() string { a.t.settings.Get(); return a.settings.Seed }, func(seed, _ string) {
		if seed == settings.SeedHex(m3.FromHue(value.Peek())) {
			return
		}
		if h, ok := seedHue(); ok {
			value.Set(h)
		}
	})
	m3.Slider(value, 0, 360, m3.SliderSpec{Label: "Hue", Thickness: 16, Hue: true, Key: "hue"})
}

func (a *app) playbackCacheCard() {
	sc := m3.Live()
	text := ui.NewSignal(a.cacheSongsText)
	ui.Watch(func() string { a.t.cache.Get(); a.t.settings.Get(); return a.cacheSongsText }, func(v, _ string) { text.Set(v) })
	ui.Watch(text.Get, func(v, _ string) { a.cacheSongsText = v })
	limitError := derive(func() string { return a.cacheLimitError }, a.t.cache)
	location := derive(func() string {
		if a.cacheDirectoryText == "" {
			return "Default app cache folder"
		}
		return a.cacheDirectoryText
	}, a.t.cache)
	dirError := derive(func() string { return a.cacheDirError }, a.t.cache)
	hasDirError := ui.NewMemo(func() bool { return dirError.Get() != "" })
	a.settingsCard("Playback cache", m3.IconFolder, func() {
		ui.Column().Style(s.Gap(12)).Children(func() {
			settingLabel("Keep recent songs", "Enter any non-negative whole number and press Enter to apply. Set 0 to turn the cache off. Older songs are removed first; each is kept in the format YouTube serves it, in a private Meiro cache folder.")
			ui.Row().Children(func() {
				m3.TextField(m3.TextFieldSpec{
					Value: text, Label: "Songs to cache", Suffix: "songs", Width: 240, Key: "audio-cache-limit", Error: limitError.Get,
					OnSubmit: a.on(func() {
						if limit, err := strconv.Atoi(strings.TrimSpace(a.cacheSongsText)); err == nil && limit >= 0 {
							a.setAudioCacheLimit(limit)
							a.cacheLimitError = ""
						} else {
							a.cacheLimitError = "Enter a whole number of 0 or more"
						}
						a.touch(a.t.cache)
					}),
				})
			})
			settingLabel("Cache folder", "Meiro creates a private ‘Meiro Audio Cache’ folder inside this location. Changing folders removes the songs Meiro cached in the old one.")
			ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
				boundText(m3.BodyMedium, location.Get, sc.OnSurfaceVariant).Style(s.MinWidth(0), s.Grow(1), s.SingleLine(true))
				m3.IconButton(m3.IconButtonSpec{
					Icon: m3.IconFolder, Label: "Choose cache folder", Kind: m3.OutlinedIcon, Size: m3.Small40, Key: "audio-cache-folder",
					OnClick: a.on(a.chooseAudioCacheDirectory),
				})
			})
			ui.Show(hasDirError, func() {
				boundText(m3.BodyMedium, dirError.Get, sc.Error)
			})
		})
	})
}

func (a *app) soundCard() {
	sc := m3.Live()
	normalize := settingSignal(a, func() bool { return a.settings.NormalizeLoudness }, a.setNormalizeLoudness)
	logVolume := settingSignal(a, func() bool { return a.settings.LogVolume }, func(on bool) {
		a.settings.LogVolume = on
		a.saveSettings()
		a.applyLoudness()
	})
	eqOn := settingSignal(a, func() bool { return a.settings.EQOn }, func(on bool) {
		a.settings.EQOn = on
		a.applyEQ()
	})
	a.normalizeEQBands()
	bands := make([]*ui.Signal[float64], player.EQBandCount)
	for i := range bands {
		bands[i] = settingSignal(a, func() float64 {
			return a.settings.EQBands[i]
		}, func(v float64) {
			a.settings.EQBands[i] = v
			if a.eqApplied[i] != v {
				copy(a.eqApplied[:], a.settings.EQBands)
				a.player.SetEQ(a.eqBands())
				a.scheduleEQ()
			}
		})
	}
	eqOff := func() bool { a.t.settings.Get(); return !a.settings.EQOn }
	a.settingsCard("Sound", m3.IconVolumeUp, func() {
		settingSwitchRow("Normalize loudness", "Adjust track gain to keep songs at a more consistent volume. Requires a signed-in YouTube session.", "Normalize loudness", normalize)
		settingSwitchRow("Logarithmic volume", "Give the volume slider finer steps at low volumes.", "Logarithmic volume", logVolume)
		settingSwitchRow("Equaliser", "Shape ten bands of the sound as you adjust them, without restarting the stream.", "Equaliser on", eqOn)
		region(a, "the equaliser presets", func() int {
			a.t.settings.Get()
			selected := -1
			for i, preset := range eqPresets {
				if slices.Equal(a.settings.EQBands, preset.bands) {
					selected = i
					break
				}
			}
			return selected
		}, func(selected int) {
			ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
				for i, preset := range eqPresets {
					m3.Button(m3.ButtonSpec{
						Label: preset.name, Kind: m3.Tonal, Size: m3.ExtraSmall32,
						Toggle: true, Selected: i == selected, Off: eqOff, Key: "eq-preset-" + preset.name,
						OnClick: a.on(func() {
							copy(a.settings.EQBands, preset.bands)
							copy(a.eqApplied[:], preset.bands)
							a.applyEQ()
						}),
					})
				}
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.MaxWidth(640), s.Gap(4), s.Justify(s.SpaceBetween)).Children(func() {
			for i := range player.EQBandCount {
				ui.Column().Style(s.Gap(6), s.Width(m3.MinTarget), s.Align(s.Center)).Children(func() {
					m3.Slider(bands[i], -eqBoostRangeDB, eqBoostRangeDB, m3.SliderSpec{
						Label: eqLabels[i] + " dB", Key: "eq-" + strconv.Itoa(i),
						Thickness: 6, Vertical: true, Off: eqOff,
					}).Style(s.Height(148), s.Width(s.Fill))
					m3.Text(m3.LabelLarge, eqLabels[i]).Style(s.TextColor(sc.OnSurfaceVariant))
				})
			}
		})
	})
}

func (a *app) playbackCard() {
	accountAudio := settingSignal(a, func() bool { return a.settings.AccountAudio }, func(on bool) {
		a.settings.AccountAudio = on
		a.syncAudioAuth()
		a.saveSettings()
	})
	skipDisliked := settingSignal(a, func() bool { return a.settings.AutoSkipDisliked }, func(on bool) {
		a.settings.AutoSkipDisliked = on
		a.saveSettings()
	})
	a.settingsCard("Playback", m3.IconMusicNote, func() {
		settingSwitchRow("Play audio as my account", "Gives YouTube Premium its higher bitrate. Needs sign-in; starting a song takes a few seconds longer.", "Play audio as my account", accountAudio)
		settingSwitchRow("Auto-skip disliked songs", "Only songs known to be disliked are skipped.", "Skip disliked songs", skipDisliked)
	})
}

func (a *app) crossfadeCard() {
	sc := m3.Live()
	on := settingSignal(a, func() bool { return a.settings.Crossfade }, func(on bool) {
		a.settings.Crossfade = on
		a.applyCrossfade()
		a.saveSettings()
	})
	seconds := settingSignal(a, func() float64 { return float64(a.settings.CrossfadeSeconds) }, func(v float64) {
		a.settings.CrossfadeSeconds = int(math.Round(v))
		a.applyCrossfade()
		a.saveSettings()
	})
	a.settingsCard("Crossfade", m3.IconMusicNote, func() {
		settingSwitchRow("Fade between tracks", "", "Crossfade on", on)
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			m3.Text(m3.LabelLarge, "Duration").Style(s.TextColor(sc.OnSurfaceVariant), s.Width(64), s.Shrink(0))
			m3.Slider(seconds, settings.MinCrossfade, settings.MaxCrossfade, m3.SliderSpec{
				Label: "Crossfade duration", Thickness: 16, Key: "crossfade-seconds",
				Off: func() bool { a.t.settings.Get(); return !a.settings.Crossfade },
			}).Style(s.Grow(1))
			boundText(m3.TitleMedium, func() string { return strconv.Itoa(int(math.Round(seconds.Get()))) + " s" }, sc.OnSurface).
				Style(s.Width(48), s.Shrink(0), s.TextAlign(s.End), s.FontWeight(s.Weight(m3.TitleMedium.Emphasis)))
		})
	})
}

func (a *app) aiFilterCard() {
	exclude := settingSignal(a, func() bool { return a.settings.ExcludeAIGenerated }, a.setExcludeAIGenerated, a.t.settings, a.t.library)
	a.settingsCard("AI-generated songs", m3.IconMusicNote, func() {
		settingSwitchRow("Skip AI-generated songs",
			"Skip songs YouTube marks as made with AI. Meiro checks before each song plays; unlabelled AI music may still play.",
			"Exclude AI-generated songs", exclude)
	})
}

// swatch is a colour to choose. Whether it is chosen is bound, so the
// radius springs and the border follows as the choice changes.
func (a *app) swatch(name, hex string) {
	seed, _ := settings.ParseSeed(hex)
	fill, on := seed, s.RGB(255, 255, 255)
	if m3.Contrast(fill, on) < 3 {
		on = s.RGB(24, 24, 27)
	}
	selected := derive(func() bool { return !a.settings.Dynamic && !a.settings.Matugen && hex == a.settings.Seed }, a.t.settings)
	radius := m3.Animate(func() float32 {
		if selected.Get() {
			return 16
		}
		return 28
	}, m3.SpatialFast)
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key("swatch-"+hex).
		Style(s.Width(56), s.Height(56), s.Background(fill), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr { return s.Radius(max(radius.Get(), 0)) }), s.Pressed(s.Radius(12)),
			s.BorderWidth(3),
			s.BorderColor(func() s.Color {
				switch {
				case selected.Get():
					return a.scheme().Surface
				case hovered.Get():
					return a.scheme().OnSurface.Alpha(0.16)
				}
				return s.Transparent
			}),
			s.Dynamic(func() s.Attr {
				if selected.Get() {
					return m3.ElevationOf(1)
				}
				return s.Attr{}
			})).
		Label(name).Tooltip(name).OnHover(func(in bool) { hovered.Set(in) }).
		OnClick(a.on(func() {
			a.settings.Seed, a.settings.Dynamic, a.settings.Matugen = hex, false, false
			a.saveSettings()
		}))
	b.Children(func() {
		ui.Show(selected, func() {
			ui.Icon(m3.IconCheck).Style(s.FontSize(28), s.TextColor(on))
		})
	})
}

func (a *app) stylePreview(seed s.Color, dark bool, style m3.Style) m3.Scheme {
	t := &a.theme
	if t.previews == nil || seed != t.previewSeed || dark != t.previewDark {
		t.previews, t.previewSeed, t.previewDark = make(map[m3.Style]m3.Scheme, len(m3.Styles())), seed, dark
	}
	if preview, ok := t.previews[style]; ok {
		return preview
	}
	preview := m3.NewScheme(m3.NewPalettes(seed, style), dark)
	t.previews[style] = preview
	return preview
}

// styleTile is a palette to choose; like a swatch it shows whether it is
// chosen as the theme changes.
func (a *app) styleTile(style m3.Style) {
	preview := ui.NewMemo(func() m3.Scheme {
		th := a.th.Get()
		return a.stylePreview(th.Seed, th.Dark, style)
	})
	selected := ui.NewMemo(func() bool { return a.th.Get().Style == style })
	hovered := ui.NewSignal(false)
	border := func() s.Color {
		switch {
		case selected.Get():
			return a.scheme().Primary
		case hovered.Get():
			return a.scheme().OnSurface.Alpha(0.16)
		}
		return s.Transparent
	}
	b := ui.ButtonBase().Key("style-" + style.String())
	b.Style(s.Direction(s.Vertical), s.Align(s.Stretch), s.Width(138), s.MinHeight(120), s.Padding(14), s.Gap(10), s.Radius(m3.ExtraLarge-4),
		s.Background(func() s.Color { return preview.Get().PrimaryContainer }), s.Cursor(s.CursorPointer), s.BorderWidth(3), s.BorderColor(border)).
		Label(style.String()).OnHover(func(in bool) { hovered.Set(in) }).
		OnClick(a.on(func() {
			a.settings.Style = int(style)
			a.saveSettings()
		}))
	b.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			for _, dot := range []func(m3.Scheme) s.Color{
				func(p m3.Scheme) s.Color { return p.Primary },
				func(p m3.Scheme) s.Color { return p.Secondary },
				func(p m3.Scheme) s.Color { return p.Tertiary },
			} {
				ui.Box().Style(s.Width(22), s.Height(22), s.Radius(m3.Full), s.Background(func() s.Color { return dot(preview.Get()) }))
			}
			ui.Spacer()
			ui.Show(selected, func() {
				ui.Icon(m3.IconCheck).Style(s.FontSize(20), s.TextColor(func() s.Color { return preview.Get().OnPrimaryContainer }))
			})
		})
		ui.Column().Style(s.Gap(2)).Children(func() {
			m3.EmphasizedText(m3.TitleSmall, style.String()).Style(s.TextColor(func() s.Color { return preview.Get().OnPrimaryContainer }))
			m3.Text(m3.BodySmall, style.Blurb()).Style(s.TextColor(func() s.Color { return preview.Get().OnPrimaryContainer.Alpha(0.8) }), s.MaxLines(2))
		})
	})
}

func (a *app) appIconTile(opt appIconOption) {
	selected := derive(func() bool { return a.settings.AppIcon == opt.id }, a.t.settings)
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Key("app-icon-"+string(opt.id)).
		Style(s.Direction(s.Vertical), s.Align(s.Center), s.Width(108), s.Padding(12, 8), s.Gap(8), s.Radius(m3.Large),
			s.Background(func() s.Color {
				sc := a.scheme()
				switch {
				case selected.Get():
					return sc.PrimaryContainer
				case hovered.Get():
					return sc.OnSurface.Alpha(m3.StateHover)
				}
				return sc.SurfaceContainer
			}),
			s.BorderWidth(2),
			s.BorderColor(func() s.Color {
				if selected.Get() {
					return a.scheme().Primary
				}
				return s.Transparent
			}),
			s.Cursor(s.CursorPointer)).
		Label(opt.label).Tooltip(opt.label).OnHover(func(in bool) { hovered.Set(in) }).
		OnClick(a.on(func() {
			a.settings.AppIcon = opt.id
			a.syncDesktop()
			a.saveSettings()
		}))
	b.Children(func() {
		if src := appIconPreview(opt.id); src != nil {
			ui.Image(src).Fit(ui.Contain).Style(s.Width(48), s.Height(48))
		}
		m3.Text(m3.LabelMedium, opt.label).Style(s.TextAlign(s.Center), s.MaxLines(1), s.TextColor(func() s.Color {
			if selected.Get() {
				return a.scheme().OnPrimaryContainer
			}
			return a.scheme().OnSurface
		}))
	})
}

func (a *app) accountCard() {
	sc := m3.Live()
	type accountKey struct {
		session *session
		thumb   string
		err     string
	}
	a.settingsCard("Account", m3.IconPerson, func() {
		region(a, "the account settings", func() accountKey {
			k := accountKey{session: a.account.session.Get()}
			if k.session != nil {
				k.thumb = k.session.details.Thumbnail
			}
			if s := &a.account.signIn; !s.open.Get() {
				k.err = s.err.Get()
			}
			return k
		}, func(k accountKey) {
			ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
				if current := k.session; current != nil {
					a.avatar(current.name(), current.details.Thumbnail, 128, 56)
					ui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
						m3.EmphasizedText(m3.TitleMedium, current.name()).Style(s.SingleLine(true))
						if current.details.Email != "" {
							m3.Text(m3.BodyMedium, current.details.Email).Style(s.SingleLine(true), s.TextColor(sc.OnSurfaceVariant))
						}
					})
					m3.Button(m3.ButtonSpec{Label: "Sign out", Icon: m3.IconLogout, Kind: m3.Tonal, Size: m3.Medium56, Key: "sign-out", OnClick: a.on(a.signOut)})
					return
				}
				settingLabel("Not signed in", "Sign in to see your library. Browsing and playing work without it.").Style(s.Grow(1))
				m3.Button(m3.ButtonSpec{Label: "Sign in", Icon: m3.IconLogin, Size: m3.Medium56, Key: "sign-in", OnClick: a.on(a.openSignIn)})
			})
			if k.err != "" {
				m3.Text(m3.BodyMedium, k.err).Style(s.TextColor(sc.Error), s.MaxLines(3))
			}
		})
	})
}

func (a *app) chooseAudioCacheDirectory() {
	defaultRoot, _ := mygo.App.Path(mygo.PathCache)
	current := a.cacheDirectoryText
	if current == "" {
		current = defaultRoot
	}
	limit, parent := a.settings.CacheSongs, a.desktop.window()
	type chosen struct {
		root  string
		cache *audio.Cache
		err   string
	}
	spawn(a, func() chosen {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: parent, Title: "Choose audio cache folder", DefaultPath: current,
			Directory: true, CreateDirectories: true,
		})
		if err != nil {
			return chosen{err: "Could not open the folder picker: " + err.Error()}
		}
		if len(paths) == 0 {
			return chosen{}
		}
		root, err := filepath.Abs(paths[0])
		if err != nil {
			return chosen{err: "Could not use that folder: " + err.Error()}
		}
		if filepath.Clean(root) == filepath.Clean(current) {
			return chosen{root: root}
		}
		cache, root, err := audio.Open(root, limit)
		if err != nil {
			return chosen{err: "Could not use that folder: " + err.Error()}
		}
		return chosen{root: root, cache: cache}
	}, func(c chosen) {
		if c.err != "" {
			a.cacheDirError = c.err
			a.touch(a.t.cache)
			return
		}
		if c.root == "" {
			return
		}
		if c.cache != nil {
			c.cache.SetLimit(a.settings.CacheSongs)
			if previous := a.replaceAudioCache(c.cache); previous != nil {
				a.run(func() {
					previous.Close()
					if previous.Dir() != c.cache.Dir() {
						previous.Purge()
					}
				})
			}
		}
		a.settings.CacheDirectory = c.root
		if filepath.Clean(c.root) == filepath.Clean(defaultRoot) {
			a.settings.CacheDirectory = ""
		}
		a.cacheDirectoryText, a.cacheDirError = c.root, ""
		a.touch(a.t.cache)
		a.saveSettings()
	})
}

func (a *app) desktopCard() {
	a.settingsCard("Desktop", m3.IconNotifications, func() {
		ui.Column().Style(s.Gap(4)).Children(func() {
			if runtime.GOOS == "darwin" {
				a.notchSetting()
				keepRunning := settingSignal(a, func() bool { c := a.closeToBackgroundChoice(); return c != nil && *c }, func(on bool) {
					a.answerClose(on, true)
				})
				ui.Row().Key("keep-running").Style(s.Gap(16), s.Align(s.Center), s.Padding(8, 0)).Children(func() {
					settingLabel("Keep running when closed", "Hide the window and keep Meiro running. Reopen it from the Dock, notch or menu bar.").Style(s.Grow(1))
					m3.Switch(keepRunning, "Keep running in background")
				})
			} else {
				a.desktopSwitch("Track notifications", "Announce each new track. Clicking one brings Meiro back.",
					func() bool { return a.settings.NotifyTrack }, func(on bool) {
						a.settings.NotifyTrack = on
						if !on {
							a.notificationArtwork.stop()
						}
					})
				a.desktopSwitch("Menu bar icon", "Keep Meiro in the menu bar with play, next and quit.",
					func() bool { return a.settings.ShowTray }, func(on bool) {
						a.settings.ShowTray = on
						a.syncDesktop()
					})
				if trayMarkSupported(runtime.GOOS) {
					mark := settingSignal(a, func() int {
						if a.settings.TrayMark == settings.TrayMarkOMark {
							return 1
						}
						return 0
					}, func(v int) {
						if v == 1 {
							a.settings.TrayMark = settings.TrayMarkOMark
						} else {
							a.settings.TrayMark = settings.TrayMarkWordmark
						}
						a.syncDesktop()
						a.saveSettings()
					})
					ui.Row().Style(s.Gap(16), s.Align(s.Center), s.Padding(8, 0)).Children(func() {
						settingLabel("Tray icon", "Choose which icon appears in the system tray; the O mark is more subtle.").Style(s.Grow(1))
						m3.ButtonGroup("tray-mark", mark, []string{"Wordmark", "O mark"})
					})
				}
				a.desktopSwitch("Close to tray", "Closing the window keeps Meiro running in the tray instead of quitting.",
					func() bool { return a.settings.CloseToTray != nil && *a.settings.CloseToTray }, func(on bool) {
						a.answerClose(on, true)
					})
			}
			a.desktopSwitch("Global shortcut", "Play or pause from anywhere with "+toggleShortcut+".",
				func() bool { return a.settings.GlobalShortcut }, func(on bool) {
					a.settings.GlobalShortcut = on
					a.syncShortcut()
				})
			a.mcpSetting()
			a.desktopSwitch("Discord Rich Presence", "Share the track, artist, cover and elapsed time while music plays. The status clears when playback pauses or stops.",
				func() bool { return a.settings.DiscordPresence }, func(on bool) {
					a.settings.DiscordPresence = on
					a.syncSystemMedia()
				})
			a.desktopSwitch("Open at login", "Start Meiro when you log in.",
				func() bool { return a.settings.OpenAtLogin }, func(on bool) {
					a.settings.OpenAtLogin = on
					a.desktop.setOpenAtLogin(on)
				})
		})
	})
}

func (a *app) desktopSwitch(title, body string, get func() bool, apply func(bool)) {
	on := settingSignal(a, get, func(on bool) {
		apply(on)
		a.saveSettings()
	})
	ui.Row().Style(s.Gap(16), s.Align(s.Center), s.Padding(8, 0)).Children(func() {
		settingLabel(title, body).Style(s.Grow(1))
		m3.Switch(on, title)
	})
}
