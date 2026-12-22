package lru

import (
	"slices"
	"testing"

	"pgregory.net/rapid"
)

func TestCacheMatchesALRUMapModel(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		c, values, order, key := New[int, int](rapid.IntRange(1, 3).Draw(t, "limit")), map[int]int{}, []int{}, func(t *rapid.T) int { return rapid.IntRange(0, 3).Draw(t, "key") }
		b2i := func(b bool) int {
			if b {
				return 1
			}
			return 0
		}
		drop := func(k int) []int { return slices.DeleteFunc(order, func(h int) bool { return h == k }) }
		front := func(k int) []int { return append([]int{k}, drop(k)...) }
		put, move := func(k, v int) { order = front(k); order = order[:min(len(order), c.limit)]; values[k] = v }, func(k int, ok bool) { order = front(k)[1-b2i(ok):] }
		check := func(t *rapid.T, k, got int, ok bool) {
			if want, in := values[k], slices.Contains(order, k); c.Len() != len(order) || ok != in || (in && got != want) {
				t.Fatalf("Len %d (want %d), key %d = %d, %v; model %d, present=%v", c.Len(), len(order), k, got, ok, want, in)
			}
		}
		t.Repeat(map[string]func(*rapid.T){
			"": func(t *rapid.T) {
				for k := range 4 {
					v, ok := c.Peek(k)
					check(t, k, v, ok)
				}
			},
			"All": func(t *rapid.T) {
				gone, seen := rapid.IntRange(0, 3).Draw(t, "gone"), []int{}
				for k, v := range c.All() {
					if seen = append(seen, k); v != values[k] {
						t.Fatalf("All gave %d for key %d, want %d", v, k, values[k])
					}
					if k == gone {
						c.Delete(k)
					}
				}
				if !slices.Equal(seen, order) {
					t.Fatalf("All went over %v, want %v", seen, order)
				}
				order = drop(gone)
			},
			"Put": func(t *rapid.T) { k, v := key(t), rapid.Int().Draw(t, "v"); c.Put(k, v); put(k, v) }, "Peek": func(t *rapid.T) { k := key(t); v, ok := c.Peek(k); check(t, k, v, ok) },
			"Get": func(t *rapid.T) { k := key(t); v, ok := c.Get(k); check(t, k, v, ok); move(k, ok) }, "Delete": func(t *rapid.T) { k := key(t); c.Delete(k); order = drop(k) },
			"Clear": func(t *rapid.T) { c.Clear(); order = nil }, "GetOrPut": func(t *rapid.T) {
				k, v := key(t), rapid.Int().Draw(t, "v")
				got := c.GetOrPut(k, func() int { return v })
				put(k, [2]int{v, values[k]}[b2i(slices.Contains(order, k))])
				check(t, k, got, true)
			},
		})
	})
}
