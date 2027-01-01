package m3

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"
)

func TestTheSliderHandleKeepsItsWidthAsItMoves(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		handleWidth := func(img *image.RGBA) int {
			bg, y, n := img.RGBAAt(0, 0), img.Rect.Dy()/2-8, 0
			for x := 2; x < img.Rect.Dx()-2; x++ {
				if img.RGBAAt(x, y) != bg {
					n++
				}
			}
			return n
		}
		pos, scale := tear.SliceOfN(tear.Float64Range(0, 200), 1, 8).Draw(t, "positions"), tear.Float32Range(0.75, 2).Draw(t, "scale")
		value := ui.NewSignal(pos[0])
		tt := ui.NewTester(func() { Provide(New(Config{}, false)); Slider(value, 0, 200, SliderSpec{Label: "seek", Key: "seek"}) }, 400, 80)
		tt.SetScale(scale)
		want := handleWidth(tt.Image())
		for _, p := range pos {
			value.Set(p)
			tt.Frame()
			if got := handleWidth(tt.Image()); want == 0 || got != want {
				t.Fatalf("at %v the handle is %d pixels wide, want %d", p, got, want)
			}
		}
		noUntracked(t, tt)
	})
}
