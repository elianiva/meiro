package artwork

import (
	"image"
	"image/draw"
	"sync"

	xdraw "golang.org/x/image/draw"

	"github.com/elianiva/meiro/internal/lru"
)

// scalers are the scalers of the last few pairs of sizes, by the side of the
// result and of the source. A scaler keeps its weights and its work memory,
// about 4 MB for a video's thumbnail, for the next picture of those sizes.
var scalers = struct {
	sync.Mutex
	made *lru.Cache[[2]int, xdraw.Scaler]
}{made: lru.New[[2]int, xdraw.Scaler](8)}

func scaler(to, from int) xdraw.Scaler {
	scalers.Lock()
	defer scalers.Unlock()
	return scalers.made.GetOrPut([2]int{to, from}, func() xdraw.Scaler { return xdraw.CatmullRom.NewScaler(to, to, from, from) })
}

func fit(img image.Image, side int) *image.RGBA {
	b := img.Bounds()
	crop := min(b.Dx(), b.Dy())
	x, y := b.Min.X+(b.Dx()-crop)/2, b.Min.Y+(b.Dy()-crop)/2
	src := image.Rect(x, y, x+crop, y+crop)
	out := crop
	if side > 0 && side < crop {
		out = side
	}
	dst := image.NewRGBA(image.Rect(0, 0, out, out))
	if out == crop {
		draw.Draw(dst, dst.Bounds(), img, src.Min, draw.Src)
	} else {
		scaler(out, crop).Scale(dst, dst.Bounds(), img, src, xdraw.Src, nil)
	}
	return dst
}
