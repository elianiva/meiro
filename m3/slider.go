package m3

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const hueSteps = 24

var hueStrip = func() [hueSteps + 1]style.Color {
	var strip [hueSteps + 1]style.Color
	for i := range strip {
		strip[i] = FromHue(float64(i%hueSteps) * 360 / hueSteps)
	}
	return strip
}()

const (
	waveWavelength = 30
	wavePeriodMS   = 1800
)

const (
	zeroDBMarkGap       = 3
	zeroDBMarkLength    = 6
	zeroDBMarkThickness = 2
	waveRampLength      = 10
)

func handleBox(p *ui.Painter, cx, cy, w, h float32) ui.Rect {
	scale := p.Scale()
	width := max(float32(math.Round(float64(w*scale))), 1)
	left := float32(math.Round(float64(cx*scale - width/2)))
	return ui.Rect{X: left / scale, Y: cy - h/2, W: width / scale, H: h}
}

func wavePhase(nowMillis int64) float32 {
	return -float32(nowMillis%wavePeriodMS) / wavePeriodMS * waveWavelength
}

type SliderSpec struct {
	Label        string
	Key          any
	Thickness    float32
	Wavy, Waving bool
	Hue          bool
	Vertical     bool
	Disabled     bool
	// Off, when set, is a binding that disables the slider while it is true;
	// it follows in place.
	Off func() bool
	// Tip, when set, names the value under the pointer in a tooltip that
	// follows it along the track, as a seek bar's time.
	Tip func(v float64) string
}

func Slider(value *ui.Signal[float64], lo, hi float64, spec SliderSpec) ui.Element {
	c := ui.Current()
	pal := palette()
	thick := spec.Thickness
	if thick == 0 {
		thick = 4
	}
	key := spec.Key
	if key == nil {
		key = spec.Label
	}
	const pad float32 = 10
	handleH := max(thick+16, 24)
	opts := ui.SliderOptions{}
	if spec.Vertical {
		opts.Orientation = ui.Vertical
	}
	s := ui.SliderBase(value, lo, hi, opts).Key(key).Style(style.Height(max(handleH, MinTarget)), style.Padding(0, pad, 0, pad), style.Cursor(style.CursorPointer), style.Grow(1), style.MinWidth(40)).FocusRing(false)
	if !spec.Vertical {
		s.Style(style.Margin(-slop(max(handleH, 32)), 0))
	}
	if spec.Label != "" {
		s.Label(spec.Label)
	}
	if spec.Vertical {
		s.Style(style.Padding(pad))
	}
	if spec.Disabled {
		s.Disabled(true)
	}
	if spec.Off != nil {
		s.Disabled(spec.Off)
	}
	if spec.Tip != nil && !spec.Vertical {
		hover := ui.NewSignal(lo)
		s.OnPointerMove(func(x, _ float32) {
			// Across the track, inside the padding, as SliderBase maps it.
			f := (x - pad) / max(s.LayoutBounds().W-2*pad, 1)
			hover.Set(lo + float64(min(max(f, 0), 1))*(hi-lo))
		})
		s.Tooltip(func() string { return spec.Tip(hover.Get()) }).TooltipFollowsPointer(style.Horizontal)
	}

	down := ui.NewSignal(false)
	s.OnPress(func(d bool) { down.Set(d) })
	handleAnim := Animate(func() float32 { return pick(down.Get(), float32(2), 4) }, SpatialFast)
	// Waving is a plain value: nothing to follow.
	waveAnim := ui.NewAnimated(pick(spec.Waving, float32(2.4), 0), SpatialDefault.animation())
	still := ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
	ui.Effect(func() {
		if spec.Off != nil {
			spec.Off()
		}
		pal()
		value.Get()
		handleAnim.Get()
		waveAnim.Get()
		down.Get()
		s.Repaint()
	})

	s.Draw(func(p *ui.Painter, r ui.Rect) {
		sc := pal.peek()
		active, inactive, handle := sc.Primary, sc.SecondaryContainer, sc.Primary
		if spec.Hue {
			inactive = sc.SurfaceContainerHighest
		}
		if spec.Disabled || spec.Off != nil && ui.Untrack(spec.Off) {
			active, inactive, handle = sc.OnSurface.Alpha(0.38), sc.OnSurface.Alpha(0.12), sc.OnSurface.Alpha(0.38)
		}
		frac := float32(0)
		if hi > lo {
			frac = float32((value.Peek() - lo) / (hi - lo))
		}
		frac = min(max(frac, 0), 1)
		pressed, focused := down.Peek(), s.FocusVisible()
		handleW := handleAnim.Peek()
		amplitude := float32(0)
		if spec.Wavy {
			amplitude = waveAnim.Peek()
		}
		x0, x1 := r.X+pad, r.X+r.W-pad
		cy := r.Y + r.H/2
		hx := x0 + (x1-x0)*frac
		gap := float32(6)
		if pressed {
			gap = 4
		}
		radius := thick / 2

		if spec.Vertical {
			cx := r.X + r.W/2
			y0, y1 := r.Y+pad, r.Y+r.H-pad
			hy := y1 - (y1-y0)*frac
			p.Fill(ui.Rect{X: cx - thick/2, Y: y0, W: thick, H: y1 - y0}, inactive, radius)
			mid := y1
			if lo < 0 && hi > 0 {
				mid = y1 - (y1-y0)*float32(-lo/(hi-lo))
				p.Fill(ui.Rect{X: cx - thick/2 - zeroDBMarkGap - zeroDBMarkLength, Y: mid - zeroDBMarkThickness/2, W: zeroDBMarkLength, H: zeroDBMarkThickness}, handle, 1)
			}
			if span := max(mid, hy) - min(mid, hy); span > 1 {
				p.Fill(ui.Rect{X: cx - thick/2, Y: min(mid, hy), W: thick, H: span}, active, radius)
			}
			d := max(thick+10, 18)
			if pressed {
				d += 2
			}
			p.Fill(ui.Rect{X: cx - d/2, Y: hy - d/2, W: d, H: d}, handle, d/2)
			if focused {
				p.Border(ui.Rect{X: cx - d/2 - 3, Y: hy - d/2 - 3, W: d + 6, H: d + 6}, sc.Secondary, 2, 6)
			}
			return
		}

		if spec.Hue {
			track := ui.Rect{X: x0, Y: cy - thick/2, W: x1 - x0, H: thick}
			p.Clip(track, radius, func() {
				w := track.W / hueSteps
				for i := range hueSteps {
					p.FillGradient(ui.Rect{X: track.X + w*float32(i), Y: track.Y, W: w + 0.75, H: track.H},
						ui.LinearGradient{From: hueStrip[i], To: hueStrip[i+1], Angle: 90, Oklab: true}, 0)
				}
			})
			p.Fill(ui.Rect{X: hx - 3, Y: cy - handleH/2, W: 6, H: handleH}, sc.Surface, 3)
			p.Fill(ui.Rect{X: hx - 1.5, Y: cy - handleH/2 + 2, W: 3, H: handleH - 4}, sc.OnSurface, 1.5)
			if focused {
				p.Border(ui.Rect{X: hx - 6, Y: cy - handleH/2 - 3, W: 12, H: handleH + 6}, sc.OnSurface, 2, 6)
			}
			return
		}

		if left := hx + gap + handleW/2; x1-left > 1 {
			p.Fill(ui.Rect{X: left, Y: cy - thick/2, W: x1 - left, H: thick}, inactive, radius)
			if x1-left > 14 && !spec.Wavy {
				p.Fill(ui.Rect{X: x1 - 6, Y: cy - 2, W: 4, H: 4}, active, 2)
			}
		}
		if end := hx - gap - handleW/2; end-x0 > 1 {
			if amplitude < 0.05 {
				p.Fill(ui.Rect{X: x0, Y: cy - thick/2, W: end - x0, H: thick}, active, radius)
			} else {
				phase := float32(0)
				if spec.Waving && !still {
					animatePaint(p)
					phase = wavePhase(p.Now().UnixMilli())
				}
				var path ui.Path
				first := true
				for x := x0; ; x += 1.5 {
					if x > end {
						x = end
					}
					ramp := min((x-x0)/waveRampLength, 1)
					y := cy + amplitude*ramp*float32(math.Sin(2*math.Pi*float64((x-x0-phase)/waveWavelength)))
					if first {
						path.MoveTo(x, y)
						first = false
					} else {
						path.LineTo(x, y)
					}
					if x >= end {
						p.Fill(ui.Rect{X: x - radius, Y: y - radius, W: thick, H: thick}, active, radius)
						break
					}
				}
				p.StrokePath(&path, thick, active)
				p.Fill(ui.Rect{X: x0 - radius, Y: cy - radius, W: thick, H: thick}, active, radius)
			}
		}
		p.Fill(handleBox(p, hx, cy, handleW, handleH), handle, handleW/2)
		if focused {
			p.Border(ui.Rect{X: hx - 6, Y: cy - handleH/2 - 3, W: 12, H: handleH + 6}, sc.Secondary, 2, 6)
		}
	})
	return s
}
