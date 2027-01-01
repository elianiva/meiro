package tear

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp/syntax"
	"strconv"
	"strings"
	"unicode/utf8"
)

type desc = map[string]any

// Generator makes values of type V. Tear draws one with a description in one
// step; one without draws several values of its own.
type Generator[V any] struct {
	desc   desc
	decode func(json.RawMessage) V
	draw   func(t *T, label string) V
}

// Draw takes the next value. The report shows it under label.
func (g *Generator[V]) Draw(t *T, label string) V {
	if g.draw != nil {
		return g.draw(t, label)
	}
	if label == "" {
		label = "value"
	}
	var picked map[string]json.RawMessage
	t.next([]any{desc{"name": label, "gen": desc{"kind": "object", "fields": desc{label: g.desc}}}}, &picked)
	return g.decode(picked[label])
}

// Filter draws again until keep holds, and skips the trial after 100 tries.
func (g *Generator[V]) Filter(keep func(V) bool) *Generator[V] {
	return Custom(func(t *T) V {
		for range 100 {
			if v := g.Draw(t, "filtered"); keep(v) {
				return v
			}
		}
		t.Skip("no value passed the filter")
		panic("unreachable")
	})
}

func as[V any](raw json.RawMessage) V {
	var v V
	if err := json.Unmarshal(raw, &v); err != nil {
		panic(fmt.Sprintf("tear drew %s: %v", raw, err))
	}
	return v
}

func pure[V any](d desc) *Generator[V] { return &Generator[V]{desc: d, decode: as[V]} }

// Custom builds a value from other draws.
func Custom[V any](f func(*T) V) *Generator[V] {
	return &Generator[V]{draw: func(t *T, _ string) V { return f(t) }}
}

func Map[U, V any](g *Generator[U], f func(U) V) *Generator[V] {
	if g.draw != nil {
		return &Generator[V]{draw: func(t *T, label string) V { return f(g.draw(t, label)) }}
	}
	return &Generator[V]{desc: g.desc, decode: func(raw json.RawMessage) V { return f(g.decode(raw)) }}
}

func ID[V any](v V) V { return v }

func Just[V any](v V) *Generator[V] {
	return &Generator[V]{desc: desc{"kind": "const", "value": fmt.Sprint(v)}, decode: func(json.RawMessage) V { return v }}
}

func Bool() *Generator[bool] { return pure[bool](desc{"kind": "bool"}) }

func intRange[V int | int16 | int64 | byte](lo, hi V) *Generator[V] {
	return pure[V](desc{"kind": "int", "min": lo, "max": hi})
}

// anyInt mixes small numbers with the whole range, so equal ones turn up.
func anyInt[V int | int16 | int64](lo, hi V) *Generator[V] {
	return OneOf(intRange[V](-10, 10), intRange(lo, hi))
}

func IntRange(lo, hi int) *Generator[int]       { return intRange(lo, hi) }
func Int64Range(lo, hi int64) *Generator[int64] { return intRange(lo, hi) }
func Int() *Generator[int]                      { return anyInt(math.MinInt, math.MaxInt) }
func Int64() *Generator[int64]                  { return anyInt(int64(math.MinInt64), math.MaxInt64) }

func Int16() *Generator[int16] { return anyInt(int16(math.MinInt16), math.MaxInt16) }
func Byte() *Generator[byte]   { return intRange[byte](0, math.MaxUint8) }

// Float64Range draws an end of the range or a point on a grid of 1/1024.
func Float64Range(lo, hi float64) *Generator[float64] {
	grid := Map(Int64Range(int64(math.Ceil(lo*1024)), int64(math.Floor(hi*1024))), func(n int64) float64 { return float64(n) / 1024 })
	return OneOf(grid, grid, grid, Just(lo), Just(hi))
}

func Float32Range(lo, hi float32) *Generator[float32] {
	return Map(Float64Range(float64(lo), float64(hi)), func(f float64) float32 { return float32(f) })
}

// SampledFrom draws one of values. The report shows its index, and the value
// when it is a plain one.
func SampledFrom[S ~[]V, V any](values S) *Generator[V] {
	names := make([]any, len(values))
	for i, v := range values {
		names[i] = strconv.Itoa(i)
		if k := reflect.ValueOf(v).Kind(); k >= reflect.Bool && k <= reflect.Float64 || k == reflect.String {
			names[i] = fmt.Sprintf("%d: %v", i, v)
		}
	}
	return &Generator[V]{desc: desc{"kind": "element", "values": names}, decode: func(raw json.RawMessage) V {
		i, _, _ := strings.Cut(as[string](raw), ":")
		return values[atoi(i)]
	}}
}

func OneOf[V any](gens ...*Generator[V]) *Generator[V] {
	branches := make([]any, len(gens))
	for i, g := range gens {
		if g.draw != nil {
			return &Generator[V]{draw: func(t *T, label string) V {
				return gens[IntRange(0, len(gens)-1).Draw(t, label+" branch")].Draw(t, label)
			}}
		}
		branches[i] = desc{"kind": "tuple", "of": []any{desc{"kind": "const", "value": i}, g.desc}}
	}
	return &Generator[V]{desc: desc{"kind": "oneOf", "of": branches}, decode: func(raw json.RawMessage) V {
		parts := as[[]json.RawMessage](raw)
		return gens[as[int](parts[0])].decode(parts[1])
	}}
}

// Ptr draws a pointer, and nil as well when allowNil is set.
func Ptr[V any](g *Generator[V], allowNil bool) *Generator[*V] {
	some := Map(g, func(v V) *V { return &v })
	if !allowNil {
		return some
	}
	return OneOf(Just[*V](nil), some)
}

func SliceOf[V any](g *Generator[V]) *Generator[[]V] { return SliceOfN(g, 0, -1) }

func SliceOfN[V any](g *Generator[V], lo, hi int) *Generator[[]V] {
	if hi < 0 {
		hi = lo + 16
	}
	if g.draw != nil {
		return &Generator[[]V]{draw: func(t *T, label string) []V {
			out := make([]V, IntRange(lo, hi).Draw(t, label+" length"))
			for i := range out {
				out[i] = g.Draw(t, label)
			}
			return out
		}}
	}
	return &Generator[[]V]{desc: desc{"kind": "array", "of": g.desc, "minLen": lo, "maxLen": hi}, decode: func(raw json.RawMessage) []V {
		parts := as[[]json.RawMessage](raw)
		out := make([]V, len(parts))
		for i, p := range parts {
			out[i] = g.decode(p)
		}
		return out
	}}
}

// SliceOfNDistinct draws values with different keys.
func SliceOfNDistinct[V any, K comparable](g *Generator[V], lo, hi int, key func(V) K) *Generator[[]V] {
	if hi < 0 {
		hi = lo + 16
	}
	return &Generator[[]V]{draw: func(t *T, label string) []V {
		n := IntRange(lo, hi).Draw(t, label+" length")
		seen, out := map[K]bool{}, make([]V, 0, n)
		for range 20 * (n + 1) {
			if len(out) == n {
				return out
			}
			if v := g.Draw(t, label); !seen[key(v)] {
				seen[key(v)] = true
				out = append(out, v)
			}
		}
		if len(out) < lo {
			t.Skip("too few distinct values")
		}
		return out
	}}
}

func MapOfN[K comparable, V any](keys *Generator[K], values *Generator[V], lo, hi int) *Generator[map[K]V] {
	distinct := SliceOfNDistinct(keys, lo, hi, ID[K])
	return &Generator[map[K]V]{draw: func(t *T, label string) map[K]V {
		out := map[K]V{}
		for _, k := range distinct.Draw(t, label+" keys") {
			out[k] = values.Draw(t, label)
		}
		return out
	}}
}

// Permutation draws an order of values.
func Permutation[S ~[]V, V any](values S) *Generator[S] {
	if len(values) < 2 {
		return Just(values)
	}
	swaps := make([]any, len(values)-1)
	for i := range swaps {
		swaps[i] = desc{"kind": "int", "min": i, "max": len(values) - 1}
	}
	return &Generator[S]{desc: desc{"kind": "tuple", "of": swaps}, decode: func(raw json.RawMessage) S {
		out := append(S(nil), values...)
		for i, j := range as[[]int](raw) {
			out[i], out[j] = out[j], out[i]
		}
		return out
	}}
}

func String() *Generator[string] { return StringN(0, 64, -1) }

// StringN draws lo to hi runes, cut to at most size bytes when size is not -1.
func StringN(lo, hi, size int) *Generator[string] {
	if hi < 0 {
		hi = lo + 64
	}
	return Map(pure[string](desc{"kind": "string", "minLen": lo, "maxLen": hi}), func(s string) string { return cut(s, size) })
}

func cut(s string, size int) string {
	for size >= 0 && len(s) > size {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}

func RuneFrom(runes []rune) *Generator[rune] {
	values := make([]any, len(runes))
	for i, r := range runes {
		values[i] = string(r)
	}
	return &Generator[rune]{desc: desc{"kind": "element", "values": values}, decode: func(raw json.RawMessage) rune {
		r, _ := utf8.DecodeRuneInString(as[string](raw))
		return r
	}}
}

func StringOfN(g *Generator[rune], lo, hi, size int) *Generator[string] {
	return Map(SliceOfN(g, lo, hi), func(rs []rune) string { return cut(string(rs), size) })
}

// StringMatching draws strings that match expr. A repeat with no upper bound
// adds up to eight more.
func StringMatching(expr string) *Generator[string] {
	re, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		panic(err)
	}
	return &Generator[string]{desc: matching(re), decode: func(raw json.RawMessage) string {
		var b strings.Builder
		flatten(&b, as[any](raw))
		return b.String()
	}}
}

func flatten(b *strings.Builder, v any) {
	switch v := v.(type) {
	case string:
		b.WriteString(v)
	case []any:
		for _, part := range v {
			flatten(b, part)
		}
	}
}

func matching(re *syntax.Regexp) desc {
	parts := func() []any {
		out := make([]any, len(re.Sub))
		for i, sub := range re.Sub {
			out[i] = matching(sub)
		}
		return out
	}
	repeat := func(lo, hi int) desc {
		return desc{"kind": "array", "of": matching(re.Sub[0]), "minLen": lo, "maxLen": hi}
	}
	switch re.Op {
	case syntax.OpEmptyMatch, syntax.OpBeginText, syntax.OpEndText:
		return desc{"kind": "const", "value": ""}
	case syntax.OpLiteral:
		return desc{"kind": "const", "value": string(re.Rune)}
	case syntax.OpCharClass:
		var values []any
		for i := 0; i < len(re.Rune); i += 2 {
			for r := re.Rune[i]; r <= re.Rune[i+1]; r++ {
				values = append(values, string(r))
			}
		}
		return desc{"kind": "element", "values": values}
	case syntax.OpCapture:
		return matching(re.Sub[0])
	case syntax.OpConcat:
		return desc{"kind": "tuple", "of": parts()}
	case syntax.OpAlternate:
		return desc{"kind": "oneOf", "of": parts()}
	case syntax.OpQuest:
		return repeat(0, 1)
	case syntax.OpStar:
		return repeat(0, 8)
	case syntax.OpPlus:
		return repeat(1, 9)
	case syntax.OpRepeat:
		if re.Max < 0 {
			return repeat(re.Min, re.Min+8)
		}
		return repeat(re.Min, re.Max)
	case syntax.OpNoMatch, syntax.OpAnyCharNotNL, syntax.OpAnyChar, syntax.OpBeginLine, syntax.OpEndLine, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
	}
	panic("tear: StringMatching does not support " + re.String())
}
