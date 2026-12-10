package m3

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type NavItem struct {
	ID             string
	Label          string
	Icon, Selected *ui.SVG
	Hint           []KeyPart
}

const (
	RailCollapsed float32 = 96
	RailExpanded  float32 = 236
)

const (
	railInset     float32 = 20
	railIconInset float32 = 16
)

const (
	navRowHeight             = 64
	collapsedIndicatorHeight = 32
	expandedIndicatorHeight  = 56
)

var railSpring = Spring{260, 1}

const railFadeGain = 3

type RailSpec struct {
	Items    []NavItem
	Footer   []NavItem
	Selected ui.Reader[string]
	Expanded ui.Reader[bool]
	TopInset float32
	OnSelect func(id string)
	OnToggle func()
}

func Rail(spec RailSpec) ui.Element {
	sc := palette()
	rail := ui.Column().Key("m3-rail")
	p := Animate(func() float32 { return pick(spec.Expanded.Get(), float32(1), 0) }, railSpring)
	progress := func() float32 { return min(max(p.Get(), 0), 1) }
	width := func() float32 { return RailCollapsed + (RailExpanded-RailCollapsed)*progress() }
	expanded := func() bool { return progress() > 0.5 }
	fade := func() float32 { return min(abs32(2*progress()-1)*railFadeGain, 1) }
	rail.Style(s.Width(width), s.Shrink(0), s.Height(s.Fill), s.Overflow(s.ClipX), s.PaddingY(12), s.Gap(4), s.Background(func() s.Color { return sc().SurfaceContainerLow }), s.Align(s.Start))
	rail.Children(func() {
		if spec.TopInset > 0 {
			ui.Box().Style(s.Height(spec.TopInset), s.Width(s.Fill), s.NoShrink(true)).DragWindow()
		}
		menu := railMenu(progress, expanded, sc)
		reachBy := slop(32)
		menu.Style(s.Margin(-reachBy, -reachBy, -reachBy, RailCollapsed/2-MinTarget/2))
		menu.OnClick(func() {
			if spec.OnToggle != nil {
				spec.OnToggle()
			}
		})
		ui.Box().Style(s.Height(16))
		for _, item := range spec.Items {
			navItem(item, spec, progress, expanded, fade, width, sc)
		}
		ui.Spacer()
		for _, item := range spec.Footer {
			navItem(item, spec, progress, expanded, fade, width, sc)
		}
	})
	return rail
}

func railMenu(open func() float32, expanded func() bool, sc pal) ui.Element {
	label := func() string { return pick(expanded(), "Collapse navigation", "Expand navigation") }
	b := ui.ButtonBase().Key("rail-menu").Group()
	b.Style(s.Width(MinTarget), s.Height(MinTarget), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer), Fade(EffectsFast)).Label(label).Tooltip(label)
	b.Children(func() {
		shape := ui.Box().Style(s.Width(32), s.Height(32), s.Radius(16), s.Align(s.Center), s.Justify(s.Center), stateFill(b, sc, func(sc *Scheme) (s.Color, s.Color) { return s.Transparent, sc.OnSurfaceVariant }, yes), Fade(EffectsFast))
		focusRing(b, shape, fixed(16), sc)
		shape.Children(func() {
			icons := ui.Box().Style(s.Width(24), s.Height(24), s.Align(s.Center), s.Justify(s.Center))
			icons.Children(func() {
				ui.Icon(IconMenu).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(24), s.Height(24),
					s.Opacity(func() float32 { return 1 - open() }), s.Rotate(func() float32 { return 180 * open() }))
				ui.Icon(IconMenuOpen).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(24), s.Height(24),
					s.Opacity(open), s.Rotate(func() float32 { return 180 * (open() - 1) }))
			})
		})
	})
	return b
}

func navItem(item NavItem, spec RailSpec, progress func() float32, expanded func() bool, fade, railWidth func() float32, sc pal) {
	selected := func() bool { return spec.Selected.Get() == item.ID }
	b := ui.ButtonBase().Key(item.ID).Group()
	b.OnClick(func() {
		if spec.OnSelect != nil {
			spec.OnSelect(item.ID)
		}
	})
	b.Style(s.Direction(s.Vertical), s.Width(railWidth), s.Height(navRowHeight), s.Justify(s.Start), s.Align(s.Start), s.Cursor(s.CursorPointer)).Label(item.Label)
	b.Children(func() {
		selAnim := Animate(func() float32 { return pick(selected(), float32(1), 0) }, SpatialDefault)
		height := func() float32 {
			return collapsedIndicatorHeight + (expandedIndicatorHeight-collapsedIndicatorHeight)*progress()
		}
		pill := ui.Row().Style(s.Radius(Full), s.Align(s.Center),
			s.Width(func() float32 { return railWidth() - 2*railInset }),
			s.Height(height),
			s.Margin(func() s.Edges {
				return s.Pad(22+6*progress()-height()/2, railInset, 0, railInset)
			}),
			s.Shrink(0), s.Overflow(s.ClipX), s.PaddingX(railIconInset), s.Gap(8),
			s.Dynamic(func() s.Attr {
				c := sc()
				sel := selected()
				fill := s.Transparent
				if sel {
					fill = c.SecondaryContainer.Alpha(min(max(selAnim.Get(), 0), 1))
				}
				hover := StateFill(s.Transparent, c.OnSurface, true, false, false)
				press := StateFill(s.Transparent, c.OnSurface, false, true, false)
				if sel {
					press = StateFill(c.SecondaryContainer, c.OnSurface, false, true, false)
				}
				focus := StateFill(fill, c.OnSurface, false, false, true)
				var onHover, focusHover s.Attr
				if !sel {
					onHover, focusHover = s.GroupHover(s.Background(hover)), s.GroupHover(s.Background(focus))
				}
				return s.Of(s.Background(fill), onHover, s.GroupPressed(s.Background(press)),
					s.When(b.FocusVisible, s.Of(s.Background(focus), focusHover, s.GroupPressed(s.Background(press)))))
			}),
			Fade(EffectsFast))
		focusRing(b, pill, fixed(Full), sc)
		pill.Children(func() {
			ui.Icon(func() *ui.SVG {
				if selected() && item.Selected != nil {
					return item.Selected
				}
				return item.Icon
			}).Style(s.FontSize(24), s.TextColor(func() s.Color { return pick(selected(), sc().OnSecondaryContainer, sc().OnSurfaceVariant) }), s.NoShrink(true))
		})
		labelColor := s.TextColor(func() s.Color { return pick(selected(), sc().OnSecondaryContainer, sc().OnSurfaceVariant) })
		expandedLabelLeft := railInset + railIconInset + 24 + 8
		ui.Show(expanded, func() {
			label := ui.Box().Key(item.Label).Style(s.Position(s.Absolute), s.Top(18), s.Left(expandedLabelLeft),
				s.Width(func() float32 { return railWidth() - expandedLabelLeft }), s.Height(LabelLarge.Line), s.Opacity(fade))
			label.Children(func() {
				LabelLarge.Style(ui.Text(item.Label), false).Style(labelColor, s.SingleLine(true))
			})
		}, func() {
			label := ui.Box().Key(item.Label).Style(s.Position(s.Absolute), s.Top(42), s.Left(0), s.Width(RailCollapsed), s.Height(LabelMedium.Line), s.Opacity(fade))
			label.Children(func() {
				LabelMedium.Style(ui.Text(item.Label), false).Style(labelColor, s.TextAlign(s.Center), s.SingleLine(true),
					s.FontWeight(func() s.Weight { return s.Weight(pick(selected(), LabelMedium.Emphasis, LabelMedium.Weight)) }))
			})
		})
		if len(item.Hint) > 0 {
			ui.Show(expanded, func() {
				ui.Box().Style(s.Position(s.Absolute), s.Top(18), s.Right(railInset+14)).PassThrough(true).Children(func() { KeyBadge(item.Hint...) })
			}, func() {
				ui.Box().Style(s.Position(s.Absolute), s.Top(20), s.Left(RailCollapsed/2+6)).PassThrough(true).Children(func() { KeyBadge(item.Hint...) })
			})
		}
	})
}

func abs32(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}
