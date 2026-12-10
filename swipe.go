package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
)

const (
	swipeCommit = 96
	swipeReach  = 160
)

func (a *app) swipeAllowed() bool {
	c := ui.Current()
	return a.swipeMods == 0 || c.Modifiers()&a.swipeMods != 0
}

type swipeRowOptions struct {
	key     string
	remove  bool
	padding float32
	radius  float32
}

// swiper is the swipe of one row: x is how far the row's main button has
// slid, dragged whether the press moved far enough to be a swipe, not a
// click.
type swiper struct {
	x       *ui.Animated
	dragged bool
}

func newSwiper() *swiper { return &swiper{x: ui.NewAnimated(0, ui.Smooth)} }

// shifted reports whether the row is away from rest. Read it in a binding.
func (sw *swiper) shifted() bool { return sw != nil && sw.x.Get() != 0 }

// swipeRow makes the main button slide with the pointer, a strip showing
// under it; sliding far enough and letting go runs act. It returns the
// pointer handler for main to take, which gets the presses as the menu does.
func (a *app) swipeRow(row, main ui.Element, sw *swiper, o swipeRowOptions, act func()) func(ev ui.PointerEvent) {
	main.Style(s.Dynamic(func() s.Attr { return s.X(sw.x.Get()) }))
	ui.Effect(func() {
		sw.x.Get()
		row.Repaint()
	})
	row.Draw(func(p *ui.Painter, r ui.Rect) {
		if dx := sw.x.Peek(); dx != 0 {
			a.swipeReveal(p, r, dx, o)
		}
	})
	var active bool
	var startX, reach float32
	return func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			sw.dragged = false
			if ev.Button != 0 || a.swipeMods != 0 && ev.Mods&a.swipeMods == 0 {
				return
			}
			active, startX, reach = true, ev.Window.X, 0
		case ui.PointerMove:
			if !active {
				return
			}
			dx := min(max(ev.Window.X-startX, -swipeReach), swipeReach)
			if max(dx, -dx) > 3 {
				sw.dragged = true
			}
			if sw.dragged {
				sw.x.Jump(dx)
				reach = max(reach, max(dx, -dx))
			}
		case ui.PointerRelease, ui.PointerCancel:
			if !active {
				return
			}
			active = false
			commit := ev.Kind == ui.PointerRelease && reach >= swipeCommit
			reach = 0
			sw.x.Set(0)
			if commit {
				a.on(act)()
			}
		}
	}
}

func (a *app) swipeReveal(p *ui.Painter, r ui.Rect, dx float32, o swipeRowOptions) {
	sc := m3.Live()
	fill, ink := sc.SecondaryContainer, sc.OnSecondaryContainer
	if o.remove {
		fill, ink = sc.ErrorContainer, sc.OnErrorContainer
	}
	strip := r
	centre := r.X + swipeGlyphInset
	if dx < 0 {
		strip.W, strip.X = -dx+o.padding, r.X+r.W+dx-o.padding
		centre = r.X + r.W - swipeGlyphInset
	} else {
		strip.W = dx + o.padding
	}
	middle := r.Y + r.H/2
	p.Clip(r, o.radius, func() {
		p.Fill(strip, ui.Untrack(fill), 0)
		p.Clip(strip, 0, func() {
			var mark ui.Path
			if o.remove {
				mark.MoveTo(centre-swipeGlyphArm, middle-swipeGlyphArm).LineTo(centre+swipeGlyphArm, middle+swipeGlyphArm)
				mark.MoveTo(centre-swipeGlyphArm, middle+swipeGlyphArm).LineTo(centre+swipeGlyphArm, middle-swipeGlyphArm)
			} else {
				mark.MoveTo(centre-swipeGlyphArm, middle).LineTo(centre+swipeGlyphArm, middle)
				mark.MoveTo(centre, middle-swipeGlyphArm).LineTo(centre, middle+swipeGlyphArm)
			}
			p.StrokePath(&mark, swipeGlyphWidth, ui.Untrack(ink))
		})
	})
}

const (
	swipeGlyphInset = 28
	swipeGlyphArm   = 8
	swipeGlyphWidth = 2.5
)
