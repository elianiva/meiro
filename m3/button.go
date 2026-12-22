package m3

import (
	"maps"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type ButtonKind int

const (
	Filled ButtonKind = iota
	Tonal
	Elevated
	Outlined
	TextOnly
)

type ButtonSize int

const (
	ExtraSmall32 ButtonSize = iota
	Compact32
	Small40
	Medium56
	Large96
	ExtraLarge136
)

type buttonDims struct {
	height, pad, icon, gap float32
	label                  Role
	square, pressed        float32
}

func (s ButtonSize) dims() buttonDims {
	switch s {
	case ExtraSmall32:
		return buttonDims{32, 12, 20, 4, LabelLarge, Medium, Small}
	case Compact32:
		return buttonDims{32, 12, 18, 4, LabelMedium, Medium, Small}
	case Medium56:
		return buttonDims{56, 24, 24, 8, TitleMedium, Large, Medium}
	case Large96:
		return buttonDims{96, 48, 32, 12, HeadlineSmall, ExtraLarge, Large}
	case ExtraLarge136:
		return buttonDims{136, 64, 40, 16, HeadlineLarge, ExtraLarge, Large}
	}
	return buttonDims{40, 16, 20, 8, LabelLarge, Medium, Small}
}

type ButtonSpec struct {
	Label        string
	Icon         *ui.SVG
	IconRotation float32
	// IconTurn is IconRotation as a function reading signals, for an icon
	// that turns as the button's state changes.
	IconTurn         func() float32
	Kind             ButtonKind
	Size             ButtonSize
	Square           bool
	Padding          float32
	Toggle, Selected bool
	Disabled         bool
	// Off, when set, is a binding that disables the button while it is true:
	// its colors follow it in place.
	Off     func() bool
	Key     any
	OnClick func()
}

func containerColors(s *Scheme, kind ButtonKind, toggle, selected bool) (container, content, outline style.Color) {
	switch kind {
	case Tonal:
		if toggle && selected {
			return s.Secondary, s.OnSecondary, style.Transparent
		}
		return s.SecondaryContainer, s.OnSecondaryContainer, style.Transparent
	case Elevated:
		if toggle && selected {
			return s.Primary, s.OnPrimary, style.Transparent
		}
		return s.SurfaceContainerLow, s.Primary, style.Transparent
	case Outlined:
		if toggle && selected {
			return s.InverseSurface, s.InverseOnSurface, style.Transparent
		}
		return style.Transparent, s.OnSurfaceVariant, s.OutlineVariant
	case TextOnly:
		return style.Transparent, s.Primary, style.Transparent
	}
	if toggle && !selected {
		return s.SurfaceContainer, s.OnSurfaceVariant, style.Transparent
	}
	return s.Primary, s.OnPrimary, style.Transparent
}

func StateFill(container, content style.Color, hovered, pressed, focused bool) style.Color {
	var op float32
	switch {
	case pressed:
		op = StatePress
	case focused:
		op = StateFocus
	case hovered:
		op = StateHover
	}
	if op == 0 {
		return container
	}
	if container.A == 0 {
		return content.Alpha(op)
	}
	return Layer(container, content, op)
}

const MinTarget = 48

func slop(side float32) float32 {
	return max((MinTarget-side)/2, 0)
}

func newButtonBase(key any) ui.Element {
	if key != nil {
		return ui.ButtonBase().Key(key)
	}
	return ui.ButtonBase()
}

// focusRing draws the keyboard focus ring of owner around shape.
func focusRing(owner, shape ui.Element, radius func() float32, p pal) {
	owner.FocusRing(false)
	shape.DrawOver(func(pt *ui.Painter, r ui.Rect) {
		if owner.FocusVisible() {
			pt.Border(ui.Rect{X: r.X - 3, Y: r.Y - 3, W: r.W + 6, H: r.H + 6}, p.peek().Primary, 2, radius()+3)
		}
	})
	repaintOnTheme(shape, p)
}

func fixed(v float32) func() float32 { return func() float32 { return v } }

// memory holds what a spring showed as its button went, for the button of
// the same key made again in the same frame (a region made anew because the
// selection flipped): the new spring goes on from there, as the old one
// would have.
var memory struct {
	sync.Mutex
	m map[any]remembered
	// sweep is the size at which the entries too old to recall are dropped.
	sweep int
}

type remembered struct {
	v  float32
	at time.Time
}

type memoryKey struct {
	what string
	key  any
}

const rememberFor = 100 * time.Millisecond

func recall(what string, key any, now time.Time) (float32, bool) {
	if key == nil {
		return 0, false
	}
	memory.Lock()
	defer memory.Unlock()
	r, ok := memory.m[memoryKey{what, key}]
	if !ok || now.Sub(r.at) > rememberFor || r.at.After(now) {
		return 0, false
	}
	return r.v, true
}

func remember(what string, key any, v float32, now time.Time) {
	if key == nil {
		return
	}
	memory.Lock()
	defer memory.Unlock()
	if memory.m == nil {
		memory.m = map[any]remembered{}
	}
	if len(memory.m) >= memory.sweep {
		maps.DeleteFunc(memory.m, func(_ any, r remembered) bool { return now.Sub(r.at) > rememberFor })
		memory.sweep = max(2*len(memory.m), 256)
	}
	memory.m[memoryKey{what, key}] = remembered{v, now}
}

// springs are the springs of the buttons showing now, by key: a button made
// anew while the one it replaces still shows (the region is made anew as the
// new one is made) goes on from where that one is.
var springs struct {
	sync.Mutex
	m map[springKey]*ui.Animated
}

type springKey struct {
	what string
	key  any
	c    *ui.Context
}

// follow is a spring heading to target, which starts where the spring of the
// same key shows, or showed just now, when there is one.
func follow(what string, key any, target func() float32) *ui.Animated {
	c := ui.Current()
	start := ui.Untrack(target)
	sk := springKey{what, key, c}
	if key != nil {
		springs.Lock()
		old := springs.m[sk]
		springs.Unlock()
		if old != nil {
			start = old.Peek()
		} else if v, ok := recall(what, key, c.Now()); ok {
			start = v
		}
	}
	r := ui.NewAnimated(start, SpatialFast.animation())
	ui.Watch(target, func(v, _ float32) { r.Set(v) })
	if key != nil {
		springs.Lock()
		if springs.m == nil {
			springs.m = map[springKey]*ui.Animated{}
		}
		springs.m[sk] = r
		springs.Unlock()
		ui.OnCleanup(func() {
			springs.Lock()
			if springs.m[sk] == r {
				delete(springs.m, sk)
			}
			springs.Unlock()
			remember(what, key, r.Peek(), c.Now())
		})
	}
	return r
}

// pressSpring springs between rest and pressed while owner is pressed.
func pressSpring(owner ui.Element, key any, rest func() float32, pressed float32) func() float32 {
	down := ui.NewSignal(false)
	owner.OnPress(func(d bool) { down.Set(d) })
	r := follow("radius", key, func() float32 {
		if down.Get() {
			return pressed
		}
		return rest()
	})
	return func() float32 { return max(r.Get(), 0) }
}

// stateFill is the background of a shape inside owner (a group): the
// container with the state layers of the hover, the press and the keyboard
// focus of owner over it. The focus layer wins over the hover one, as
// StateFill does. colors says the container and the content of the theme.
func stateFill(owner ui.Element, p pal, colors func(*Scheme) (container, content style.Color), hoverable func() bool) style.Attr {
	return style.Dynamic(func() style.Attr {
		container, content := colors(p())
		hover, press, focus := StateFill(container, content, true, false, false), StateFill(container, content, false, true, false), StateFill(container, content, false, false, true)
		var onHover, focusHover style.Attr
		if hoverable() {
			onHover, focusHover = style.GroupHover(style.Background(hover)), style.GroupHover(style.Background(focus))
		}
		return style.Of(style.Background(container), onHover, style.GroupPressed(style.Background(press)),
			style.When(owner.FocusVisible, style.Of(style.Background(focus), focusHover, style.GroupPressed(style.Background(press)))))
	})
}

func yes() bool { return true }

// ownStateFill is stateFill for the owner itself (its own hover and press).
func ownStateFill(owner ui.Element, p pal, colors func(*Scheme) (container, content style.Color)) style.Attr {
	return style.Dynamic(func() style.Attr {
		container, content := colors(p())
		hover, press, focus := StateFill(container, content, true, false, false), StateFill(container, content, false, true, false), StateFill(container, content, false, false, true)
		return style.Of(style.Background(container), style.Hover(style.Background(hover)), style.Pressed(style.Background(press)),
			style.When(owner.FocusVisible, style.Of(style.Background(focus), style.Hover(style.Background(focus)), style.Pressed(style.Background(press)))))
	})
}

const labelMeasureSlack = 4

func buttonLabel(role Role, label string, emphasized bool, size float32) ui.Element {
	if size <= 0 {
		size = role.Size
	}
	weight := role.Weight
	if emphasized {
		weight = role.Emphasis
	}
	st := style.Of(style.FontSize(size), style.FontWeight(style.Weight(weight)), style.LetterSpacing(role.Tracking))
	if font := ui.Untrack(source()).Font; font != "" {
		st = style.Of(st, style.Font(font))
	}
	width := ui.ShapeText(label, st, 0).Width
	return role.Style(ui.Text(label), emphasized).Style(style.FontSize(size), style.MinWidth(width+labelMeasureSlack))
}

func Button(spec ButtonSpec) ui.Element {
	p := palette()
	d := spec.Size.dims()
	b := newButtonBase(spec.Key)
	disabled := func() bool { return spec.Disabled || spec.Off != nil && spec.Off() }
	colors := func(sc *Scheme) (container, content, outline style.Color) {
		container, content, outline = containerColors(sc, spec.Kind, spec.Toggle, spec.Selected)
		if disabled() {
			content = sc.OnSurface.Alpha(StateDisable)
			if container.A != 0 {
				container = sc.OnSurface.Alpha(0.12)
			}
			if outline.A != 0 {
				outline = sc.OnSurface.Alpha(0.12)
			}
		}
		return
	}
	content := func() style.Color { _, c, _ := colors(p()); return c }
	pair := func(sc *Scheme) (style.Color, style.Color) { c, ct, _ := colors(sc); return c, ct }
	// The first look: what follows is in the bindings.
	outline := ui.Untrack(func() style.Color { _, _, o := colors(p.peek()); return o })

	if spec.Disabled {
		b.Disabled(true)
	}
	if spec.Off != nil {
		b.Disabled(spec.Off)
	}
	if spec.OnClick != nil {
		b.OnClick(spec.OnClick)
	}

	round := spec.Square == (spec.Toggle && spec.Selected)
	rest := d.height / 2
	if !round {
		rest = d.square
	}
	radius := pressSpring(b, spec.Key, fixed(rest), d.pressed)

	reachBy := slop(d.height)
	b.Group().Style(style.Shrink(0), style.Justify(style.Center), style.Align(style.Center), style.TextColor(content), style.Cursor(style.CursorPointer),
		style.Height(d.height+2*reachBy), style.Margin(-reachBy, 0))
	if spec.Label != "" {
		b.Label(spec.Label)
	}
	pad := d.pad
	if spec.Padding > 0 {
		pad = spec.Padding
	}
	b.Children(func() {
		shape := ui.Row().Style(style.Height(d.height), style.Padding(0, pad, 0, pad), style.Gap(d.gap), style.Radius(radius), style.Justify(style.Center), style.Align(style.Center), style.TextColor(content),
			stateFill(b, p, pair, func() bool { return !disabled() }), ui.Animate(&ui.Transition{Animation: EffectsFast.animation(), Colors: true}))
		focusRing(b, shape, radius, p)
		if outline.A != 0 {
			shape.Style(style.BorderWidth(1), style.BorderColor(func() style.Color { _, _, o := colors(p()); return o }))
		}
		if spec.Kind == Elevated {
			th := source()
			shape.Style(style.Dynamic(func() style.Attr {
				if disabled() {
					return style.Attr{}
				}
				return shadowAt(th(), 1)
			}))
		}
		shape.Children(func() {
			if spec.Icon != nil {
				icon := ui.Icon(spec.Icon).Style(style.FontSize(d.icon), style.TextColor(content))
				turn := spec.IconTurn
				if turn == nil {
					turn = fixed(spec.IconRotation)
				}
				if _, again := recall("rotate", spec.Key, ui.Current().Now()); spec.IconTurn != nil || spec.IconRotation != 0 || again {
					icon.Style(ui.LivePose(ui.AnimatedPose{Rotate: follow("rotate", spec.Key, turn)}))
				}
			}
			if spec.Label != "" {
				buttonLabel(d.label, spec.Label, true, 0).Style(style.TextColor(content), style.SingleLine(true))
			}
		})
	})
	return b
}

type IconButtonSpec struct {
	Icon *ui.SVG
	// IconFunc, when set, gives the icon as a binding that follows what it reads.
	IconFunc         func() *ui.SVG
	Label            string
	Kind             IconButtonKind
	Size             ButtonSize
	Toggle, Selected bool
	Morph            bool
	Disabled         bool
	Loading          bool
	// LabelFunc, SelectedFunc, LoadingFunc and Off, when set, are the
	// Label, Selected, Loading and Disabled as bindings: the button follows
	// them in place, its springs and focus kept.
	LabelFunc    func() string
	SelectedFunc func() bool
	LoadingFunc  func() bool
	Off          func() bool
	Key          any
	Container    Source
	Dimension    float32
	OnClick      func()
}

type IconButtonKind int

const (
	StandardIcon IconButtonKind = iota
	FilledIcon
	TonalIcon
	OutlinedIcon
)

func IconButton(spec IconButtonSpec) ui.Element {
	p := palette()
	d := spec.Size.dims()
	if spec.Dimension > 0 {
		d = buttonDims{height: spec.Dimension, icon: spec.Dimension * 0.5, square: spec.Dimension * 0.34, pressed: spec.Dimension * 0.26}
	}
	b := newButtonBase(spec.Key)
	selected := func() bool {
		if spec.SelectedFunc != nil {
			return spec.SelectedFunc()
		}
		return spec.Selected
	}
	disabled := func() bool { return spec.Disabled || spec.Off != nil && spec.Off() }

	colors := func(sc *Scheme) (container, content, outline style.Color) {
		sel := selected()
		switch spec.Kind {
		case FilledIcon:
			container, content, outline = containerColors(sc, Filled, spec.Toggle, sel)
		case TonalIcon:
			container, content, outline = containerColors(sc, Tonal, spec.Toggle, sel)
		case OutlinedIcon:
			container, content, outline = containerColors(sc, Outlined, spec.Toggle, sel)
		default:
			content = sc.OnSurfaceVariant
			if spec.Container != nil {
				container, content = spec.Container(), sc.OnSurface
			}
			if spec.Toggle && sel {
				content = sc.Primary
			}
		}
		if disabled() {
			content = sc.OnSurface.Alpha(StateDisable)
			if container.A != 0 {
				container = sc.OnSurface.Alpha(0.12)
			}
		}
		return
	}
	content := func() style.Color { _, c, _ := colors(p()); return c }
	pair := func(sc *Scheme) (style.Color, style.Color) { c, ct, _ := colors(sc); return c, ct }
	outlineOf := func() style.Color { _, _, o := colors(p()); return o }
	if spec.Disabled || spec.Loading {
		b.Disabled(true)
	}
	if spec.Off != nil || spec.LoadingFunc != nil {
		b.Disabled(func() bool {
			return spec.Off != nil && spec.Off() || spec.LoadingFunc != nil && spec.LoadingFunc()
		})
	}
	if spec.OnClick != nil {
		b.OnClick(spec.OnClick)
	}

	radius := pressSpring(b, spec.Key, func() float32 {
		if selected() && (spec.Toggle || spec.Morph) {
			return d.square
		}
		return d.height / 2
	}, d.pressed)

	side, reachBy := d.height, slop(d.height)
	b.Group().Style(style.Justify(style.Center), style.Align(style.Center), style.Shrink(0), style.TextColor(content), style.Cursor(style.CursorPointer), Fade(EffectsFast))
	if reachBy > 0 {
		b.Style(style.Width(MinTarget), style.Height(MinTarget), style.Margin(-reachBy))
	} else {
		b.Style(style.Width(side), style.Height(side))
	}
	switch {
	case spec.LabelFunc != nil:
		b.Label(spec.LabelFunc).Tooltip(spec.LabelFunc)
	case spec.Label != "":
		b.Label(spec.Label).Tooltip(spec.Label)
	}
	b.Children(func() {
		shape := ui.Box().Style(style.Width(side), style.Height(side), style.Radius(radius), style.Align(style.Center), style.Justify(style.Center),
			stateFill(b, p, pair, func() bool { return !disabled() }), Fade(EffectsFast))
		focusRing(b, shape, radius, p)
		if o := ui.Untrack(func() style.Color { _, _, o := colors(p.peek()); return o }); o.A != 0 {
			shape.Style(style.BorderWidth(1), style.BorderColor(outlineOf))
		}
		shape.Children(func() {
			icon := func() {
				if spec.IconFunc != nil {
					ui.Icon(spec.IconFunc).Style(style.FontSize(d.icon), style.TextColor(content))
					return
				}
				ui.Icon(spec.Icon).Style(style.FontSize(d.icon), style.TextColor(content))
			}
			spinner := func() { loadingIndicator(d.icon*1.4, true, content, nil) }
			switch {
			case spec.LoadingFunc != nil:
				ui.Show(spec.LoadingFunc, spinner, icon)
			case spec.Loading:
				spinner()
			default:
				icon()
			}
		})
	})
	return b
}

type FABSpec struct {
	Icon    *ui.SVG
	Label   string
	Size    FABSize
	Tone    FABTone
	Key     any
	Radius  float32
	OnClick func()
}

type FABSize int

const (
	FABMedium FABSize = iota
	FABSmall
	FABLarge
)

type FABTone int

const (
	FABPrimaryContainer FABTone = iota
	FABSecondaryContainer
	FABTertiaryContainer
	FABPrimary
)

func FAB(spec FABSpec) ui.Element {
	th := source()
	p := palette()
	b := newButtonBase(spec.Key)
	colors := func(sc *Scheme) (container, content style.Color) {
		switch spec.Tone {
		case FABSecondaryContainer:
			return sc.SecondaryContainer, sc.OnSecondaryContainer
		case FABTertiaryContainer:
			return sc.TertiaryContainer, sc.OnTertiaryContainer
		case FABPrimary:
			return sc.Primary, sc.OnPrimary
		}
		return sc.PrimaryContainer, sc.OnPrimaryContainer
	}
	content := func() style.Color { _, c := colors(p()); return c }
	size, radius, icon := float32(56), Large, float32(24)
	switch spec.Size {
	case FABSmall:
		size, radius, icon = 40, Medium, 24
	case FABLarge:
		size, radius, icon = 96, ExtraLarge, 36
	}
	if spec.Radius > 0 {
		radius = spec.Radius
	}
	if spec.OnClick != nil {
		b.OnClick(spec.OnClick)
	}
	r := pressSpring(b, spec.Key, fixed(radius), max(radius/2, Small/2))
	b.Style(style.Height(size), style.Radius(r),
		style.Dynamic(func() style.Attr {
			t := th()
			container, content := colors(&t.Scheme)
			hover, press, focus := StateFill(container, content, true, false, false), StateFill(container, content, false, true, false), StateFill(container, content, false, false, true)
			return style.Of(style.Background(container), shadowAt(t, 3),
				style.Hover(style.Background(hover), shadowAt(t, 4)), style.Pressed(style.Background(press)),
				style.When(b.FocusVisible, style.Of(style.Background(focus), style.Hover(style.Background(focus), shadowAt(t, 4)), style.Pressed(style.Background(press)))))
		}),
		style.Justify(style.Center), style.Align(style.Center), style.Gap(8), style.Shrink(0),
		style.TextColor(content), style.Cursor(style.CursorPointer), Fade(EffectsFast))
	focusRing(b, b, r, p)
	if spec.Label == "" {
		b.Style(style.Width(size))
		if spec.Icon != nil {
			b.Label("Action")
		}
	} else {
		b.Style(style.PaddingX(16)).Label(spec.Label)
	}
	b.Children(func() {
		ui.Icon(spec.Icon).Style(style.FontSize(icon), style.TextColor(content))
		if spec.Label != "" {
			buttonLabel(LabelLarge, spec.Label, true, 16).Style(style.TextColor(content), style.SingleLine(true))
		}
	})
	return b
}

func Chip(label string, selected bool, key any) ui.Element {
	p := palette()
	b := newButtonBase(key)
	colors := func(sc *Scheme) (container, content, outline style.Color) {
		if selected {
			return sc.SecondaryContainer, sc.OnSecondaryContainer, style.Transparent
		}
		return style.Transparent, sc.OnSurfaceVariant, sc.OutlineVariant
	}
	content := func() style.Color { _, c, _ := colors(p()); return c }
	pair := func(sc *Scheme) (style.Color, style.Color) { c, ct, _ := colors(sc); return c, ct }
	b.Group().Style(style.Height(MinTarget), style.Margin(-slop(32), 0), style.Shrink(0), style.Justify(style.Center), style.Align(style.Center),
		style.Cursor(style.CursorPointer)).Label(label)
	b.Children(func() {
		shape := ui.Row().Style(style.Height(32), style.Padding(0, 12, 0, 12), style.Gap(8), style.Radius(Small), style.Justify(style.Center), style.Align(style.Center),
			stateFill(b, p, pair, yes), style.TextColor(content), Fade(EffectsFast))
		focusRing(b, shape, fixed(Small), p)
		if selected {
			shape.Style(style.BorderWidth(0))
		} else {
			shape.Style(style.BorderWidth(1), style.BorderColor(func() style.Color { _, _, o := colors(p()); return o }))
		}
		shape.Children(func() {
			if selected {
				ui.Icon(IconCheck).Style(style.FontSize(18), style.TextColor(content))
			}
			buttonLabel(LabelLarge, label, false, 0).Style(style.TextColor(content), style.SingleLine(true))
		})
	})
	return b
}

func IconChip(icon *ui.SVG, label string, key any) ui.Element {
	p := palette()
	b := newButtonBase(key)
	b.Group().Style(style.Width(MinTarget), style.Height(MinTarget), style.Margin(-slop(32)), style.Justify(style.Center), style.Align(style.Center), style.Shrink(0),
		style.Cursor(style.CursorPointer)).Label(label)
	pair := func(sc *Scheme) (style.Color, style.Color) { return style.Transparent, sc.OnSurfaceVariant }
	content := func() style.Color { return p().OnSurfaceVariant }
	b.Children(func() {
		shape := ui.Box().Style(style.Width(32), style.Height(32), style.Radius(Small), style.Align(style.Center), style.Justify(style.Center), style.TextColor(content),
			stateFill(b, p, pair, yes), style.BorderWidth(1), style.BorderColor(func() style.Color { return p().OutlineVariant }), Fade(EffectsFast))
		focusRing(b, shape, fixed(Small), p)
		shape.Children(func() {
			ui.Icon(icon).Style(style.FontSize(18), style.TextColor(content))
		})
	})
	return b
}

// ButtonGroup is a connected button group: selected is the chosen segment.
func ButtonGroup(key any, selected *ui.Signal[int], labels []string, icons []*ui.SVG) ui.Element {
	p := palette()
	group := ui.SegmentedBase(selected)
	group.Group.Key(key).Style(style.Gap(2), style.Align(style.Center), style.Shrink(0)).Children(func() {
		for i, label := range labels {
			on := func() bool { return selected.Get() == i }
			seg := group.Segment()
			outer, inner := float32(20), Small
			left, right := inner, inner
			if i == 0 {
				left = outer
			}
			if i == len(labels)-1 {
				right = outer
			}
			tl := Animate(func() float32 { return pick(on(), outer, left) }, SpatialFast)
			tr := Animate(func() float32 { return pick(on(), outer, right) }, SpatialFast)
			seg.Group().Style(style.Height(MinTarget), style.Margin(-slop(40), 0), style.PaddingX(0), style.Justify(style.Center), style.Align(style.Center),
				style.Cursor(style.CursorPointer)).Label(label)
			colors := func(sc *Scheme) (container, content style.Color) {
				if on() {
					return sc.Secondary, sc.OnSecondary
				}
				return sc.SecondaryContainer, sc.OnSecondaryContainer
			}
			content := func() style.Color { _, c := colors(p()); return c }
			seg.Children(func() {
				ui.Row().Style(style.Height(40), style.Padding(0, 16, 0, 16), style.Gap(8), style.Justify(style.Center), style.Align(style.Center),
					stateFill(seg, p, colors, yes),
					style.TextColor(content),
					style.Dynamic(func() style.Attr {
						a, c := max(tl.Get(), 0), max(tr.Get(), 0)
						return style.Radius(a, c, c, a)
					}),
					Fade(EffectsFast)).Children(func() {
					if i < len(icons) && icons[i] != nil {
						ui.Icon(icons[i]).Style(style.FontSize(18), style.TextColor(content))
					}
					weight := func() style.Weight { return style.Weight(pick(on(), LabelLarge.Emphasis, LabelLarge.Weight)) }
					buttonLabel(LabelLarge, label, true, 0).Style(style.TextColor(content), style.FontWeight(weight), style.SingleLine(true))
				})
			})
		}
	})
	return group.Group
}
