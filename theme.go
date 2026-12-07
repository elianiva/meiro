package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
)

type themeState struct {
	cached                  *m3.Theme
	cachedCfg               m3.Config
	cachedDark              bool
	dynamic                 s.Color
	dynamicOK               bool
	dynamicFor              string
	previews                map[m3.Style]m3.Scheme
	previewSeed             s.Color
	previewDark             bool
	buttonsDark, buttonsSet bool
	// glides is the theme each window shows: the target, glided to.
	glides  map[*ui.Context]func() *m3.Theme
	refocus []*ui.Element
}

// themeGlide is how long the colors take to go from one theme to the next.
const themeGlide = 420 * time.Millisecond

// glide is the theme the window c shows: when the target (a.th) changes, the
// colors cross-fade to it over themeGlide, from where they showed. m3
// elements read it in bindings, so nothing is remade.
func (a *app) glide() func() *m3.Theme {
	target := a.th
	to := ui.NewSignal(target.Peek())
	from := to.Peek().Scheme
	k := ui.NewAnimated(1, ui.Animation{Duration: themeGlide, Ease: ui.Linear})
	shown := ui.NewMemo(func() *m3.Theme {
		th, v := to.Get(), k.Get()
		if v >= 1 {
			return th
		}
		mix := *th
		mix.Scheme = from.Mix(th.Scheme, 1-(1-v)*(1-v)*(1-v))
		return &mix
	})
	ui.Watch(target.Get, func(th, prev *m3.Theme) {
		if prev == nil {
			return
		}
		from = shown.Peek().Scheme
		to.Set(th)
		k.Jump(0)
		k.Set(1)
	})
	return shown.Get
}

// buildTheme is the m3 theme the settings, the colors file and the artwork
// ask for, the same pointer while they ask for the same. It is the source
// of a.th; a.glide shows it.
func (a *app) buildTheme(systemDark bool) *m3.Theme {
	t := &a.theme
	cfg := a.settings.Theme(uiFont)
	if a.settings.Dynamic && !a.settings.Matugen && t.dynamicOK {
		cfg.Seed = t.dynamic
	}
	if a.settings.Matugen {
		cfg.Colors = a.colors
	}
	if t.cached == nil || t.cachedCfg != cfg || t.cachedDark != systemDark {
		t.cached, t.cachedCfg, t.cachedDark = m3.New(cfg, systemDark), cfg, systemDark
	}
	return t.cached
}

// followArtwork takes the dominant colour of the cover once it is ready,
// and reports whether the dynamic colour changed.
func (a *app) followArtwork() bool {
	t := &a.theme
	art := a.current.Thumbnail
	if !a.settings.Dynamic || a.settings.Matugen || art == "" || t.dynamicFor == art {
		return false
	}
	colour, has, ready := a.thumbs.Colour(art)
	if !ready {
		return false
	}
	t.dynamicFor = art
	if has {
		t.dynamic, t.dynamicOK = colour, true
		return true
	}
	return false
}

// keepFocusThroughTheme and restoreFocus keep the focus in the search fields
// when a theme change makes the region holding them anew (it did, because
// something in it took its colors once with m3.Of): call the first before
// building the fields and the second after.
func (a *app) keepFocusThroughTheme() {
	ui.Watch(a.th.Get, func(_, prev *m3.Theme) {
		if prev == nil {
			return
		}
		a.theme.refocus = nil
		for _, f := range []*ui.Element{&a.searchField, &a.settingsSearch.field} {
			if f.Valid() && f.Focused() {
				a.theme.refocus = append(a.theme.refocus, f)
			}
		}
	})
}

func (a *app) restoreFocus() {
	for _, f := range a.theme.refocus {
		if f.Valid() {
			f.Focus()
		}
	}
	a.theme.refocus = nil
}
