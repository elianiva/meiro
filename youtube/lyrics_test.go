package youtube

import (
	"fmt"
	"testing"

	"pgregory.net/rapid"
)

func TestParseTimedLyricsReadsCuedLinesInOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		text, start := rapid.StringMatching(`[A-Za-z0-9]{0,8}`).Draw(t, "text"), rapid.IntRange(0, 900000).Draw(t, "start")
		got := parseTimedLyrics(decodeResponse([]byte(fmt.Sprintf(rapid.SampledFrom([]string{`{"timedLyricsData":[{"lyricLine":" %s ","cueRange":{"startTimeMilliseconds":%d}},{"lyricLine":"no cue"}]}`, `{"timedLyricsData":[{"lyricLine":" %s ","cueRange":{"startTimeMilliseconds":"%d"}},{"lyricLine":"no cue"}]}`}).Draw(t, "shape"), text, start))))
		if len(got) != 1 || got[0].Start.Milliseconds() != int64(start) || got[0].Text != text || len(parseTimedLyrics(decodeResponse([]byte(`{"a":[]}`)))) != 0 {
			t.Fatalf("got %v, want one line %d %q", got, start, text)
		}
	})
}
