package lyrics

import (
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func TestIndexAndTextMatchALinearScan(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		texts := rapid.SliceOfN(rapid.String(), 0, 6).Draw(t, "texts")
		times := rapid.SliceOfN(rapid.Int64Range(0, 1000), len(texts), len(texts)).Draw(t, "times")
		slices.Sort(times)
		lines, words := make([]Line, len(times)), make([]Word, len(times))
		for i, at := range times {
			lines[i], words[i] = Line{At: time.Duration(at), Text: texts[i]}, Word{At: time.Duration(at)}
		}
		pos := time.Duration(rapid.Int64Range(-1, 1001).Draw(t, "position"))
		want := len(times) - 1
		if first := slices.IndexFunc(times, func(at int64) bool { return at > int64(pos) }); first >= 0 {
			want = first - 1
		}
		if li, wi, text := IndexAt(lines, pos), IndexWordAt(words, pos), Text(lines); li != want || wi != want || text != strings.TrimSpace(strings.Join(texts, "\n")) {
			t.Fatalf("IndexAt = %d, IndexWordAt = %d, want %d; Text = %q, want %q", li, wi, want, text, strings.TrimSpace(strings.Join(texts, "\n")))
		}
	})
}
