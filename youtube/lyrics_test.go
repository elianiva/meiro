package youtube

import (
	"fmt"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

func TestParseTimedLyricsReadsCuedLinesInOrder(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		text, start := tear.StringMatching(`[A-Za-z0-9]{0,8}`).Draw(t, "text"), tear.IntRange(0, 900000).Draw(t, "start")
		got := parseTimedLyrics(decodeResponse([]byte(fmt.Sprintf(tear.SampledFrom([]string{`{"timedLyricsData":[{"lyricLine":" %s ","cueRange":{"startTimeMilliseconds":%d}},{"lyricLine":"no cue"}]}`, `{"timedLyricsData":[{"lyricLine":" %s ","cueRange":{"startTimeMilliseconds":"%d"}},{"lyricLine":"no cue"}]}`}).Draw(t, "shape"), text, start))))
		if len(got) != 1 || got[0].Start.Milliseconds() != int64(start) || got[0].Text != text || len(parseTimedLyrics(decodeResponse([]byte(`{"a":[]}`)))) != 0 {
			t.Fatalf("got %v, want one line %d %q", got, start, text)
		}
	})
}
