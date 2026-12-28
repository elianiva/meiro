package m3

import (
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Mode int

const (
	System Mode = iota
	Light
	Dark
)

func (m Mode) String() string {
	switch m {
	case Light:
		return "Light"
	case Dark:
		return "Dark"
	}
	return "System"
}

func Modes() []Mode { return []Mode{System, Light, Dark} }

type Config struct {
	Seed   style.Color
	Style  Style
	Mode   Mode
	Font   string
	Colors *Colors
}

var DefaultSeed = style.Hex("#6750a4")

type Theme struct {
	Config
	Dark     bool
	Scheme   Scheme
	ui       *ui.Theme
	uiBase   ui.Theme
	uiScheme Scheme
}

func New(cfg Config, systemDark bool) *Theme {
	if cfg.Seed == (style.Color{}) {
		cfg.Seed = DefaultSeed
	}
	dark := systemDark
	switch cfg.Mode {
	case Light:
		dark = false
	case Dark:
		dark = true
	}
	p := NewPalettes(cfg.Seed, cfg.Style)
	scheme := NewScheme(p, dark)
	if cfg.Colors != nil {
		cfg.Colors.apply(&scheme)
	}
	return &Theme{Config: cfg, Dark: dark, Scheme: scheme}
}

var baseline = sync.OnceValue(func() *Theme { return New(Config{}, false) })

// active is where the elements made now take their colors from: the theme
// each window follows. An element holds the source it was made under and
// reads its colors through it in bindings, so a change of the theme (or a
// glide from one to another) updates it in place, with nothing remade.
var (
	activeMu sync.RWMutex
	active   = map[*ui.Context]*provider{}
)

// provider is the theme source that one part of a window gave, over the one
// that the window had before.
type provider struct {
	get   func() *Theme
	under *provider
}

// window is the context of the window being made or handled, nil outside.
func window() (c *ui.Context) {
	defer func() { _ = recover() }()
	return ui.Current()
}

// provide records get for the window being made, and drops it when the part
// of the view that gave it goes. The parts that stay keep theirs: a list in
// one of them still makes rows. A window that closes and opens again must not
// leave the old theme and its window behind.
func provide(get func() *Theme) {
	c := window()
	activeMu.Lock()
	p := &provider{get, active[c]}
	active[c] = p
	activeMu.Unlock()
	ui.OnCleanup(func() {
		activeMu.Lock()
		defer activeMu.Unlock()
		top := active[c]
		for at := &top; *at != nil; at = &(*at).under {
			if *at == p {
				*at = p.under
				break
			}
		}
		if top == nil {
			delete(active, c)
		} else {
			active[c] = top
		}
	})
}

// Provide makes th the theme of the elements made from now on in this
// window, and gives the window its colors.
func Provide(th *Theme) {
	provide(func() *Theme { return th })
	c := ui.Current()
	c.SetTheme(th.UI(ui.Untrack(c.Theme)))
}

// ProvideLive makes the theme that get returns the theme of the elements
// made from now on in this window. get is read in bindings (a memo's Get),
// so the elements follow it. The caller gives the window its colors
// (Theme.UI).
func ProvideLive(get func() *Theme) { provide(get) }

// source is the theme the element being made follows: a tracked read.
func source() func() *Theme {
	activeMu.RLock()
	p := active[window()]
	activeMu.RUnlock()
	if p != nil {
		return p.get
	}
	return baseline
}

// pal is the colors of the theme an element follows; a read inside a
// binding follows the theme.
type pal func() *Scheme

func palette() pal {
	th := source()
	return func() *Scheme { return &th().Scheme }
}

// peek is the scheme now, for paint callbacks, which follow nothing.
func (p pal) peek() *Scheme { return ui.Untrack(p) }

// repaintOnTheme repaints e when the theme changes.
func repaintOnTheme(e ui.Element, p pal) {
	ui.Watch(p, func(_, _ *Scheme) { e.Repaint() })
}

func (t *Theme) UI(base *ui.Theme) *ui.Theme {
	s := t.Scheme
	if t.ui != nil && t.uiScheme == s && t.uiBase == *base {
		return t.ui
	}
	u := *base
	u.Dark = t.Dark
	u.Background = s.Surface
	u.Surface = s.SurfaceContainerHigh
	u.SurfaceHover = Layer(s.SurfaceContainerHigh, s.OnSurface, StateHover)
	u.SurfacePressed = Layer(s.SurfaceContainerHigh, s.OnSurface, StatePress)
	u.Border = s.OutlineVariant
	u.Text = s.OnSurface
	u.TextMuted = s.OnSurfaceVariant
	u.Accent = s.Primary
	u.AccentHover = Layer(s.Primary, s.OnPrimary, StateHover)
	u.AccentPressed = Layer(s.Primary, s.OnPrimary, StatePress)
	u.AccentText = s.OnPrimary
	u.Danger = s.Error
	u.Selection = s.Primary.Alpha(0.32)
	u.Focus = s.Secondary
	u.Inverse = s.InverseSurface
	u.InverseText = s.InverseOnSurface
	u.Scrollbar = s.Primary.Alpha(0.72)
	u.ScrollbarWidth = 4
	u.Radius = Medium
	u.Spacing = 4
	u.FontSize = 14
	u.Font = t.Font
	t.ui, t.uiScheme, t.uiBase = &u, s, *base
	return t.ui
}

const (
	StateHover   float32 = 0.08
	StateFocus   float32 = 0.10
	StatePress   float32 = 0.10
	StateDisable float32 = 0.38
)

const (
	ExtraSmall     float32 = 4
	Small          float32 = 8
	Medium         float32 = 12
	Large          float32 = 16
	LargeIncreased float32 = 20
	ExtraLarge     float32 = 28
	ExtraLargeInc  float32 = 32
	Full           float32 = 9999
)

// shadowAt is the shadow of an elevation in theme t, a constant.
func shadowAt(t *Theme, level int) style.Attr {
	k := float32(1)
	if t.Dark {
		k = 1.6
	}
	shadow := t.Scheme.Shadow
	switch level {
	case 1, 2:
		return style.Shadow(style.BoxShadow{Y: 1, Blur: 2, Color: shadow.Alpha(0.30 * k)})
	case 3:
		return style.Shadow(style.BoxShadow{Y: 1, Blur: 3, Color: shadow.Alpha(0.30 * k)})
	case 4:
		return style.Shadow(style.BoxShadow{Y: 2, Blur: 3, Color: shadow.Alpha(0.30 * k)})
	}
	return style.Attr{}
}

func shadowFor(th func() *Theme, level int) style.Attr {
	return style.Dynamic(func() style.Attr { return shadowAt(th(), level) })
}

// ElevationOf is the shadow of an elevation, for a binding: it follows the
// theme.
func ElevationOf(level int) style.Attr { return shadowAt(source()(), level) }

func Elevation(e ui.Element, level int) {
	e.Style(shadowFor(source(), level))
}

type Role struct {
	Size     float32
	Line     float32
	Weight   int
	Emphasis int
	Tracking float32
}

var (
	DisplaySmall   = Role{36, 44, 400, 500, 0}
	HeadlineMedium = Role{28, 36, 400, 600, 0}
	HeadlineSmall  = Role{24, 32, 400, 600, 0}
	TitleLarge     = Role{22, 28, 400, 600, 0}
	TitleMedium    = Role{16, 24, 500, 700, 0.15}
	TitleSmall     = Role{14, 20, 500, 700, 0.1}
	BodyLarge      = Role{16, 24, 400, 500, 0.5}
	BodyMedium     = Role{14, 20, 400, 500, 0.25}
	BodySmall      = Role{12, 16, 400, 500, 0.4}
	LabelLarge     = Role{14, 20, 500, 700, 0.1}
	LabelMedium    = Role{12, 16, 500, 700, 0.5}
	LabelSmall     = Role{11, 16, 500, 700, 0.5}
)

func (r Role) Style(e ui.Element, emphasized bool) ui.Element {
	w := r.Weight
	if emphasized {
		w = r.Emphasis
	}
	return e.Style(style.FontSize(r.Size), style.FixedLineHeight(r.Line), style.FontWeight(style.Weight(w)), style.LetterSpacing(r.Tracking))
}

func Text(r Role, s string) ui.Element {
	return r.Style(ui.Text(s), false).Style(style.TextColor(onSurface()))
}

func EmphasizedText(r Role, s string) ui.Element {
	return r.Style(ui.Text(s), true).Style(style.TextColor(onSurface()))
}

func onSurface() func() style.Color {
	p := palette()
	return func() style.Color { return p().OnSurface }
}
