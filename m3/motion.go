package m3

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Spring struct {
	Stiffness float64
	Damping   float64
}

var (
	SpatialFast    = Spring{800, 0.6}
	SpatialDefault = Spring{380, 0.8}
	SpatialSlow    = Spring{200, 0.8}
	EffectsFast    = Spring{3800, 1}
	EffectsDefault = Spring{1600, 1}
	EffectsSlow    = Spring{800, 1}
)

func (s Spring) animation() ui.Animation {
	return ui.Animation{Spring: ui.SpringOptions{
		Mass:      1,
		Stiffness: s.Stiffness,
		Damping:   2 * s.Damping * math.Sqrt(s.Stiffness),
	}}
}

// Motion is the style attribute that animates a change of position, size,
// colour and shadow along the spring.
func (s Spring) Motion() style.Attr {
	return ui.Animate(&ui.Transition{Animation: s.animation(), Position: true, Size: true, Colors: true, Shadow: true})
}

// Shared is Motion for an element that flies in from the element of another
// place that has the same match, fading over it.
func (s Spring) Shared(match any) style.Attr {
	return ui.Animate(&ui.Transition{Animation: s.animation(), Position: true, Size: true, Colors: true, Shadow: true, Match: match, Fly: true})
}

// Animate returns a value that follows target along the spring.
func Animate(target func() float32, s Spring) *ui.Animated {
	return ui.AnimateTo(target, s.animation())
}

// Fade is the style attribute that animates colour changes along the spring.
func Fade(s Spring) style.Attr {
	return ui.Animate(&ui.Transition{Colors: true, Animation: s.animation()})
}

// Rise returns a value heading to `to`, starting from `from` when entering.
func Rise(from, to float32, entering bool, s Spring) *ui.Animated {
	if !entering {
		from = to
	}
	a := ui.NewAnimated(from, s.animation())
	a.Set(to)
	return a
}
