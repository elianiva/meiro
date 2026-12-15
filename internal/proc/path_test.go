package proc

import (
	"path/filepath"
	"slices"
	"testing"

	"pgregory.net/rapid"
)

func TestExtendedPath(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		if want, path := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{t.TempDir(), t.TempDir()}), 0, 2, rapid.ID).Draw(rt, "want"), rapid.SampledFrom([]string{"", "/usr/bin"}).Draw(rt, "path"); !slices.Equal(filepath.SplitList(extendedPath(path, append(append(append([]string{}, want...), want...), filepath.Join(t.TempDir(), "nope")))), append(filepath.SplitList(path), want...)) {
			rt.Fatalf("extendedPath(%q, %q) did not return %q first", path, want, want)
		}
	})
}
