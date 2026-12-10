package m3

import (
	"math"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func pick[T any](b bool, yes, no T) T {
	if b {
		return yes
	}
	return no
}

func Switch(on *ui.Signal[bool], label string) ui.Element {
	return switchWithTrack(on, label, 52, 32)
}

func CompactSwitch(on *ui.Signal[bool], label string) ui.Element {
	return switchWithTrack(on, label, 48, 28)
}

func MiniSwitch(on *ui.Signal[bool], label string) ui.Element {
	return switchWithTrack(on, label, 40, 24)
}

func switchWithTrack(on *ui.Signal[bool], label string, trackWidth, trackHeight float32) ui.Element {
	p := palette()
	sw := ui.SwitchBase(on).Key("switch-"+label).Style(style.Width(max(trackWidth, MinTarget)), style.Height(MinTarget), style.Margin(-slop(trackHeight), 0), style.Cursor(style.CursorPointer), style.NoShrink(true)).Label(label)

	progress := Animate(func() float32 { return pick(on.Get(), float32(1), 0) }, SpatialFast)
	scheme := p
	sw.Draw(func(p *ui.Painter, r ui.Rect) {
		sc := scheme.peek()
		v := on.Peek()
		pressed, hovered, focused := p.Pressed(), p.Hovered(), sw.FocusVisible()
		pr := progress.Peek()
		track, outline, thumb, glyph := sc.SurfaceContainerHighest, sc.Outline, sc.Outline, sc.SurfaceContainerHighest
		if v {
			track, outline, thumb, glyph = sc.Primary, sc.Primary, sc.OnPrimary, sc.OnPrimaryContainer
		}
		r = ui.Rect{X: r.X + (r.W-trackWidth)/2, Y: r.Y + (r.H-trackHeight)/2, W: trackWidth, H: trackHeight}
		p.Fill(r, track, r.H/2)
		if !v {
			p.Border(r, outline, trackHeight/16, r.H/2)
		}
		size := trackHeight/2 + trackHeight/4*min(max(pr, 0), 1.2)
		if pressed {
			size = trackHeight - 4
		}
		cx := r.X + trackHeight/2 + (r.W-trackHeight)*pr
		cy := r.Y + r.H/2
		if hovered || focused {
			halo := thumb
			if !v {
				halo = sc.OnSurface
			}
			haloSize := trackHeight + 8
			p.Fill(ui.Rect{X: cx - haloSize/2, Y: cy - haloSize/2, W: haloSize, H: haloSize}, halo.Alpha(StateHover+0.02), haloSize/2)
		}
		p.Fill(ui.Rect{X: cx - size/2, Y: cy - size/2, W: size, H: size}, thumb, size/2)
		if v && pr > 0.5 {
			glyphSize := trackHeight / 2
			p.Icon(IconCheck, ui.Rect{X: cx - glyphSize/2, Y: cy - glyphSize/2, W: glyphSize, H: glyphSize}, glyph)
		}
	})
	ui.Effect(func() {
		on.Get()
		progress.Get()
		scheme()
		sw.Repaint()
	})
	return sw
}

const (
	dialogMaxWidthPercent = 92
	dialogWindowMargin    = 48
)

func Dialog(open *ui.Signal[bool], width float32, build func()) {
	c := ui.Current()
	sc, th := palette(), source()
	window := c.Size()
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(func() style.Color { return sc().Scrim.Alpha(0.4) }))
		panel.Style(style.Width(width), style.MaxWidth(style.Percent(dialogMaxWidthPercent)),
			style.MaxHeight(func() float32 { return window.Get().Height - dialogWindowMargin }),
			style.Overflow(style.Scroll), style.Padding(24), style.Gap(16), style.Radius(ExtraLarge),
			style.Background(func() style.Color { return sc().SurfaceContainerHigh }), style.TextColor(func() style.Color { return sc().OnSurface }), shadowFor(th, 3)).
			Label("dialog-panel").ScrollbarInsets(style.Pad(16, 6, 16, 0))
		build()
	})
}

func Snackbars(inset float32) {
	sc, th := palette(), source()
	col := func(f func(*Scheme) style.Color) func() style.Color { return func() style.Color { return f(sc()) } }
	inverse, onInverse := col(func(s *Scheme) style.Color { return s.InverseSurface }), col(func(s *Scheme) style.Color { return s.InverseOnSurface })
	inversePrimary := col(func(s *Scheme) style.Color { return s.InversePrimary })
	ui.ToastViewportBase(func(viewport ui.Element) {
		viewport.Style(style.Padding(16, 16, 16+inset, 16), style.Align(style.Center), style.Gap(8))
	}, func(t ui.ToastParts) {
		t.Root.Style(style.Direction(style.Horizontal), style.Align(style.Center), style.Gap(16), style.Padding(6, 8, 6, 16), style.MinHeight(48), style.MaxWidth(560),
			style.Radius(Medium), style.Background(inverse), style.TextColor(onInverse), shadowFor(th, 3), SpatialFast.Motion())
		t.Root.Children(func() {
			if t.Type == "error" {
				ui.Icon(IconError).Style(style.FontSize(20), style.TextColor(col(func(s *Scheme) style.Color { return s.Error })))
			}
			BodyMedium.Style(ui.Text(t.Title), false).Style(style.TextColor(onInverse), style.Grow(1), style.MaxLines(2))
			if t.Action != "" {
				action := t.ActionButton().Style(style.Padding(0, 12), style.Height(MinTarget), style.Radius(Full), style.Justify(style.Center), style.Align(style.Center),
					style.Cursor(style.CursorPointer), style.TextColor(inversePrimary),
					style.Dynamic(func() style.Attr {
						c := sc().InversePrimary
						return style.Of(style.Hover(style.Background(StateFill(style.Transparent, c, true, false, false))),
							style.Pressed(style.Background(StateFill(style.Transparent, c, false, true, false))))
					}))
				action.Children(func() {
					LabelLarge.Style(ui.Text(t.Action), true).Style(style.TextColor(inversePrimary))
				})
			}
			t.CloseButton().Label("Dismiss").Style(style.Width(40), style.Height(40), style.Radius(Full), style.Justify(style.Center), style.Align(style.Center),
				style.Cursor(style.CursorPointer), style.TextColor(onInverse)).Children(func() {
				ui.Icon(IconClose).Style(style.FontSize(20))
			})
		})
	})
}

func Menu(anchor ui.Element, open *ui.Signal[bool], width float32, build func()) {
	sc, th := palette(), source()
	// As before 1.0: 8 away from the anchor on either side of it, and, where
	// it would not fit from the anchor's start, from its end.
	place := ui.Placement{Offset: 8}
	if b := anchor.Bounds(); b.X+width > ui.Current().Size().Peek().Width-4 {
		place.Align = style.End
	}
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Style(style.Width(width), style.Padding(8), style.Radius(Large), style.Background(func() style.Color { return sc().SurfaceContainerHigh }),
			style.TextColor(func() style.Color { return sc().OnSurface }), shadowFor(th, 3))
		ui.Column().Style(style.Gap(2)).Role(ui.RoleMenu).Modal().OnPressOutside(func() { open.Set(false) }).FocusGroup(ui.Vertical).Children(build)
	}, place)
}

func MenuItem(label string, icon *ui.SVG) ui.Element {
	sc := palette()
	b := ui.ButtonBase().Key("menu-" + label)
	b.Style(style.Height(48), style.PaddingX(12), style.Gap(12), style.Align(style.Center), style.Radius(Medium), style.Cursor(style.CursorPointer),
		ownStateFill(b, sc, func(s *Scheme) (style.Color, style.Color) { return style.Transparent, s.OnSurface })).Label(label).Role(ui.RoleMenuItem)
	b.Children(func() {
		if icon != nil {
			ui.Icon(icon).Style(style.FontSize(24), style.TextColor(func() style.Color { return sc().OnSurfaceVariant }))
		}
		LabelLarge.Style(ui.Text(label), false).Style(style.TextColor(func() style.Color { return sc().OnSurface }), style.SingleLine(true), style.Grow(1), style.FontSize(15))
	})
	return b
}

func Art(art *ui.Bitmap, size, radius float32, overlays ...func()) ui.Element {
	sc := palette()
	box := ui.Box().Style(style.Radius(radius), style.Background(func() style.Color { return sc().SurfaceContainerHighest }), style.NoShrink(true))
	if size > 0 {
		box.Style(style.Width(size), style.Height(size))
	}
	box.Children(func() {
		if art == nil {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Icon(IconMusicNote).Style(style.FontSize(max(size*0.4, 18)), style.TextColor(func() style.Color { return sc().OnSurfaceVariant.Alpha(0.6) }))
			})
		} else {
			ui.Image(art).Fit(ui.Cover).Key("art").Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(radius)).ContentTransition(ui.ContentTransition{})
		}
		for _, overlay := range overlays {
			overlay()
		}
	})
	return box
}

func VideoBadge(artSize float32) {
	sc := palette()
	inset := min(max(artSize*0.08, 6), 24)
	available := artSize - inset*2
	fontSize := min(max(available/5.8, 6), 13)
	height := fontSize * 1.8
	width := min(fontSize*5.8, available)
	badge := ui.Box().Style(style.Width(width), style.Height(height), style.Attach(style.AnchorTopLeft, style.AnchorTopLeft), style.Top(inset), style.Left(inset), style.Radius(Full), style.Background(func() style.Color { return sc().Scrim.Alpha(0.55) }), style.Align(style.Center), style.Justify(style.Center)).Label("Video")
	badge.Children(func() {
		LabelSmall.Style(ui.Text("VIDEO"), true).Style(style.Width(width), style.FontSize(fontSize), style.FixedLineHeight(height), style.TextColor(style.RGB(255, 255, 255)), style.TextAlign(style.Center), style.SingleLine(true), style.NoShrink(true))
	})
}

func Avatar(name string, pic *ui.Bitmap, size float32) ui.Element {
	sc := palette()
	disc := ui.Box().Style(style.Width(size), style.Height(size), style.Radius(Full), style.Background(func() style.Color { return sc().PrimaryContainer }), style.NoShrink(true))
	disc.Children(func() {
		if pic != nil {
			ui.Image(pic).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(Full))
			return
		}
		initial := "?"
		for _, r := range strings.TrimSpace(name) {
			initial = string(unicode.ToUpper(r))
			break
		}
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Text(initial).Style(style.FontSize(size*0.42), style.FontWeight(600), style.TextColor(func() style.Color { return sc().OnPrimaryContainer }))
		})
	})
	return disc
}

type CarouselState struct {
	scroll *ui.ScrollState
	width  *ui.Signal[float32]
	target float32
	view   float32
	asked  bool
}

func (s *CarouselState) state() *ui.ScrollState {
	if s.scroll == nil {
		s.scroll = ui.NewScrollState()
	}
	return s.scroll
}

// X and MaxX are how far the shelf scrolled and can scroll: read in a binding
// they follow the scroll.
func (s *CarouselState) X() float32    { return s.state().X() }
func (s *CarouselState) MaxX() float32 { return s.state().MaxX() }

// Width is how wide the shelf shows, once laid out; a binding reading it
// follows it.
func (s *CarouselState) Width() float32 {
	if s.width == nil {
		s.width = ui.NewSignal(s.view)
	}
	return s.width.Get()
}

func (s *CarouselState) x() float32 { return ui.Untrack(func() float32 { return s.state().X() }) }

func (s *CarouselState) maxX() float32 { return ui.Untrack(func() float32 { return s.state().MaxX() }) }

func (s *CarouselState) gliding() bool {
	return ui.Untrack(func() bool { return s.state().Scrolling() })
}

// carouselGlide is how long a page takes to slide in.
const carouselGlide = 350 * time.Millisecond

func (s *CarouselState) Page(direction int) {
	from := s.x()
	if s.gliding() {
		from = s.target
	}
	s.target = min(max(from+float32(direction)*max(s.view*0.85, 200), 0), s.maxX())
	s.state().ScrollTo(s.target, 0, ui.Animation{Duration: carouselGlide, Ease: ui.EaseOut})
}

// CanPage, VisibleRange and NeedsMeasurement follow the scroll and the width
// of the shelf when read in a binding, as they did when every frame read them.
func (s *CarouselState) CanPage(direction int) bool {
	if direction < 0 {
		return s.X() > 1
	}
	return s.X() < s.MaxX()-1
}

func (s *CarouselState) NeedsMeasurement() bool {
	if s.Width() > 0 || s.asked {
		return false
	}
	s.asked = true
	return true
}

func (s *CarouselState) VisibleRange(count int, itemWidth, gap, padding float32, prefetch int) (first, last int) {
	if count <= 0 || itemWidth <= 0 || gap < 0 {
		return 0, 0
	}
	prefetch = max(prefetch, 0)
	step := itemWidth + gap
	view := s.Width()
	if view <= 0 {
		view = itemWidth*carouselUnmeasuredItems + gap*(carouselUnmeasuredItems-1)
	}
	x := s.X()
	first = int(math.Floor(float64((x-padding-itemWidth)/step))) + 1 - prefetch
	last = int(math.Ceil(float64((x+view-padding)/step))) + prefetch
	first = max(0, min(count, first))
	last = max(first, min(count, last))
	return first, last
}

const carouselUnmeasuredItems = 4

const carouselFoot float32 = 8

func Carousel(s *CarouselState, key any, gap, padX float32, items func()) ui.Element {
	row := ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Gap(gap), style.Align(style.Start), style.Padding(0, padX, carouselFoot, padX), style.Margin(0, 0, 12)).Key(key).TrackScroll(s.state()).
		Scrollbars(false)
	ui.Untrack(s.Width) // made here, in the shelf, not in a binding that first reads it
	size := row.Size()
	ui.Watch(func() float32 { return size.Get().Width }, func(w, _ float32) {
		s.view = w
		if s.width != nil {
			s.width.Set(w)
		}
	})
	row.Children(items)
	return row
}

type KeyPart struct {
	Text string
	Icon *ui.SVG
}

func KeyBadge(parts ...KeyPart) ui.Element {
	sc := palette()
	onTertiary := func() style.Color { return sc().OnTertiaryContainer }
	badge := ui.Box().Style(style.Direction(style.Horizontal), style.Height(22), style.Padding(0, 7, 0, 7), style.MinWidth(22), style.Gap(2), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center), style.Radius(Full), style.Background(func() style.Color { return sc().TertiaryContainer }), Fade(EffectsFast))
	Elevation(badge, 1)
	return badge.Children(func() {
		for _, p := range parts {
			if p.Icon != nil {
				ui.Icon(p.Icon).Style(style.FontSize(14), style.TextColor(onTertiary), style.NoShrink(true))
				continue
			}
			Text(LabelMedium, p.Text).Style(style.TextColor(onTertiary), style.NoWrap(true), style.NoShrink(true))
		}
	})
}
