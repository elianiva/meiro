package main

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
)

const (
	// pullRefresh is far enough past the top that a wheel notch or two cannot
	// trigger an accidental reload, while steady scrolling fills the ring.
	pullRefresh = 360
	pullSettle  = 600 * time.Millisecond
	pullDisc    = 36
)

type pullState struct {
	distance float32
}

func (a *app) pullable() bool {
	r, _ := a.route()
	return r.refreshable() && !a.page.Peek().feed.loading
}

// pullScroll is the page's OnScroll: a pull down from the top loads the
// page again. It reports whether it took the scroll.
func (a *app) pullScroll(ev ui.ScrollEvent) bool {
	if ev.Phase == ui.ScrollEnded || ev.Phase == ui.ScrollCanceled {
		// The fingers lifted short of the threshold: the disc goes at once.
		if a.pull.distance > 0 {
			a.pull = pullState{}
			a.touch(a.t.pull)
		}
		return false
	}
	if ev.DY == 0 || ev.Mods&ui.Shift != 0 || ev.Momentum || !a.pullable() {
		return false
	}
	p := &a.pull
	if ev.DY > 0 && p.distance == 0 {
		return false
	}
	if ev.DY < 0 && a.page.Peek().scroll.Y() > 0 {
		return false
	}
	p.distance -= ev.DY
	switch {
	case p.distance <= 0:
		*p = pullState{}
	case p.distance >= pullRefresh:
		*p = pullState{}
		a.reloadPage()
	case ev.Phase != ui.ScrollNoPhase:
		// The touchpad tells when the fingers lift, so the disc stays
		// while they rest on it.
		if a.pullTimer != nil {
			a.pullTimer()
			a.pullTimer = nil
		}
	default:
		if a.pullTimer != nil {
			a.pullTimer()
		}
		a.pullTimer = a.ctx.After(pullSettle, func() {
			a.pullTimer = nil
			if a.pull.distance > 0 {
				a.pull = pullState{}
				a.touch(a.t.pull)
			}
		})
	}
	a.touch(a.t.pull)
	return true
}

// pullIndicator shows the disc while a pull is on. Call it once, in the
// column of the page region.
func (a *app) pullIndicator() {
	region(a, "the pull to refresh", func() bool { a.t.pull.Get(); return a.pull.distance > 0 }, func(on bool) {
		if !on {
			return
		}
		sc := m3.Live()
		ui.Row().Style(s.Position(s.Absolute), s.Top(10), s.Left(0), s.Right(0), s.Height(pullDisc), s.Justify(s.Center), s.Align(s.Center)).PassThrough(true).Children(func() {
			disc := ui.Box().Style(s.Width(pullDisc), s.Height(pullDisc), s.Radius(m3.Full), s.Align(s.Center), s.Justify(s.Center), s.Background(sc.SurfaceContainerHigh)).
				Label("Pull to refresh")
			m3.Elevation(disc, 1)
			ui.Effect(func() {
				a.t.pull.Get()
				sc.Surface() // the theme
				disc.Repaint()
			})
			disc.Draw(func(pt *ui.Painter, r ui.Rect) {
				progress := min(a.pull.distance/pullRefresh, 1)
				const width = 2.5
				reach := min(r.W, r.H)/2 - width
				centre := [2]float32{r.X + r.W/2, r.Y + r.H/2}
				var track ui.Path
				track.Circle(centre[0], centre[1], reach)
				pt.StrokePath(&track, width, ui.Untrack(sc.OutlineVariant))
				turn := 2 * math.Pi * float64(progress)
				var arc ui.Path
				const steps = 48
				for i := range steps + 1 {
					angle := -math.Pi/2 + turn*float64(i)/steps
					x := centre[0] + reach*float32(math.Cos(angle))
					y := centre[1] + reach*float32(math.Sin(angle))
					if i == 0 {
						arc.MoveTo(x, y)
					} else {
						arc.LineTo(x, y)
					}
				}
				pt.StrokePath(&arc, width, ui.Untrack(sc.Primary))
			})
			disc.Children(func() {
				ui.Icon(m3.IconRefresh).Style(s.FontSize(16), s.TextColor(sc.Primary))
			})
		})
	})
}
