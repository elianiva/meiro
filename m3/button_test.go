package m3

import (
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestButtonMemoryKeepsOnlyWhatCanBeRecalled(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		memory.m, memory.sweep = nil, 0
		now, step := time.Unix(1e9, 0), time.Duration(tear.IntRange(1, 40).Draw(t, "ms"))*time.Millisecond
		recent := int(rememberFor/step) + 1
		for i := range tear.IntRange(1, 3000).Draw(t, "buttons") {
			now = now.Add(step)
			remember("radius", i, float32(i), now)
			for back := range min(recent, i+1) {
				if v, ok := recall("radius", i-back, now); !ok || v != float32(i-back) {
					t.Fatalf("button %d, gone for %v, came back at %v (known %v)", i-back, time.Duration(back)*step, v, ok)
				}
			}
			if len(memory.m) > 2*recent+256 {
				t.Fatalf("%d buttons remembered, %d can be recalled", len(memory.m), recent)
			}
		}
	})
}
