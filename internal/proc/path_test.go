package proc

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

func TestExtendedPath(t *testing.T) {
	tear.Check(t, func(rt *tear.T) {
		if want, path := tear.SliceOfNDistinct(tear.SampledFrom([]string{t.TempDir(), t.TempDir()}), 0, 2, tear.ID).Draw(rt, "want"), tear.SampledFrom([]string{"", "/usr/bin"}).Draw(rt, "path"); !slices.Equal(filepath.SplitList(extendedPath(path, append(append(append([]string{}, want...), want...), filepath.Join(t.TempDir(), "nope")))), append(filepath.SplitList(path), want...)) {
			rt.Fatalf("extendedPath(%q, %q) did not return %q first", path, want, want)
		}
	})
}
