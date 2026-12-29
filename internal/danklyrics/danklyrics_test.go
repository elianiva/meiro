package danklyrics

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	dux "github.com/duxlabs-dev/dux-go/lyrics"
	"pgregory.net/rapid"

	"github.com/elianiva/meiro/internal/lyrics"
)

func TestLookupConvertsAndPicksTheBestResult(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		duration := time.Duration(rapid.OneOf(rapid.Just(0), rapid.IntRange(1, 600)).Draw(t, "duration")) * time.Second
		n := 4
		if duration > 0 {
			n = 8
		}
		kinds := rapid.SliceOfN(rapid.IntRange(0, 5), n, n).Draw(t, "kinds")
		texts := rapid.SliceOfN(rapid.StringOfN(rapid.RuneFrom([]rune("abcXYZ019")), 1, 16, -1), n, n).Draw(t, "texts")
		halves := rapid.SliceOfN(rapid.IntRange(0, 1200), n, n).Draw(t, "halves")
		// Who submitted the lyrics, which few sources say.
		contributor := rapid.SampledFrom([]string{"", "omnyx"}).Draw(t, "contributor")
		credit := ""
		if contributor != "" {
			credit = ", submitted by omnyx"
		}
		calls := 0
		fetch := func(context.Context, dux.Request) (*dux.Result, error) {
			i := calls
			calls++
			switch kinds[i] {
			case 5:
				return nil, fmt.Errorf("attempt %d", i)
			case 0:
				return &dux.Result{}, nil
			}
			at := dux.Seconds(float64(halves[i]) / 2)
			name := fmt.Sprintf("p%d", i)
			if kinds[i] == 4 {
				name = ""
			}
			res := &dux.Result{Found: true, Source: dux.LRCLIB, Attribution: dux.Attribution{Name: name, Contributor: contributor}}
			if kinds[i] == 1 {
				res.Plain = "  " + texts[i] + " \n"
			} else {
				var words []dux.Word
				if kinds[i] >= 3 {
					words = []dux.Word{{Start: at, Text: texts[i] + "!"}, {Start: dux.Seconds(float64(halves[i])/2 + 0.5), Text: texts[i] + "?"}}
				}
				res.Synced = []dux.Line{{Start: at, Text: texts[i], Words: words}}
			}
			return res, nil
		}
		var early []lyrics.Result
		ctx := lyrics.WithEarly(context.Background(), func(r lyrics.Result) { early = append(early, r) })
		got, err := Lookup(ctx, fetch, lyrics.Query{Title: "T", Artist: "A", Duration: duration})
		best, bestRank, lastErr, firstWord := -1, 0, -1, -1
		for i, kind := range kinds {
			rank := []int{0, 1, 2, 3, 3, 0}[kind]
			if kind == 5 {
				lastErr = i
			}
			if rank > bestRank {
				best, bestRank = i, rank
			}
			if rank == 3 && firstWord < 0 {
				firstWord = i
			}
		}
		wantCalls := n
		if firstWord >= 0 {
			wantCalls = firstWord + 1
		}
		if calls != wantCalls {
			t.Fatalf("calls = %d, want %d", calls, wantCalls)
		}
		// Lines show early when the network is still to be asked for words.
		firstLine := slices.Index(kinds, 2)
		wantEarly := firstLine >= 0 && max(firstLine+1, n/2) < wantCalls
		if len(early) > 1 || (len(early) == 1) != wantEarly || wantEarly && (len(early[0].Synced) != 1 || early[0].Synced[0].Text != texts[firstLine] || early[0].Source != fmt.Sprintf("p%d", firstLine)+credit) {
			t.Fatalf("%v showed %#v early, want lines of attempt %d: %v", kinds, early, firstLine, wantEarly)
		}
		if best < 0 {
			if lastErr >= 0 && (err == nil || err.Error() != fmt.Sprintf("attempt %d", lastErr)) || lastErr < 0 && err != nil || got.Source != "" || got.Plain != "" || len(got.Synced) != 0 {
				t.Fatalf("all-empty lookup = %#v, %v", got, err)
			}
			return
		}
		wantSource := fmt.Sprintf("p%d", best)
		if kinds[best] == 4 {
			wantSource = string(dux.LRCLIB)
		}
		wantSource += credit
		if err != nil || got.Source != wantSource {
			t.Fatalf("lookup = %#v, %v; want source %q", got, err, wantSource)
		}
		at := time.Duration(halves[best]) * 500 * time.Millisecond
		switch kinds[best] {
		case 1:
			if got.Plain != texts[best] || len(got.Synced) != 0 {
				t.Fatalf("plain result = %#v", got)
			}
		case 2:
			if len(got.Synced) != 1 || got.Synced[0].Text != texts[best] || got.Synced[0].At != at || len(got.Synced[0].Words) != 0 {
				t.Fatalf("line result = %#v", got)
			}
		default:
			if len(got.Synced) != 1 || got.Synced[0].At != at || len(got.Synced[0].Words) != 2 || got.Synced[0].Words[0].At != at || got.Synced[0].Words[1].At != at+500*time.Millisecond || got.Synced[0].Words[1].Text != texts[best]+"?" {
				t.Fatalf("word result = %#v", got)
			}
		}
	})
}

func TestLookupDropsTimingsMadeForAnotherRecording(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		length := time.Duration(rapid.OneOf(rapid.Just(0), rapid.IntRange(1, 600)).Draw(t, "length")) * time.Second
		gap := time.Duration(rapid.IntRange(-30, 30).Draw(t, "gap")) * time.Second
		text := rapid.StringOfN(rapid.RuneFrom([]rune("abcXYZ019")), 1, 20, -1).Draw(t, "text")
		gotMS := length.Milliseconds() + gap.Milliseconds()
		first := true
		fetch := func(context.Context, dux.Request) (*dux.Result, error) {
			if !first {
				return &dux.Result{}, nil
			}
			first = false
			return &dux.Result{Found: true, Source: dux.LRCLIB, Attribution: dux.Attribution{Name: "p"}, Lyrics: dux.Lyrics{Plain: " " + text + " ", DurationMS: gotMS, Synced: []dux.Line{{Start: 1, Text: text, Words: []dux.Word{{Start: 1, Text: text}}}}}}, nil
		}
		got, err := Lookup(context.Background(), fetch, lyrics.Query{Title: "T", Artist: "A", Duration: length})
		dropped := length > 0 && gotMS > 0 && max(time.Duration(gotMS)*time.Millisecond-length, length-time.Duration(gotMS)*time.Millisecond) > 8*time.Second
		if err != nil || got.Plain != text || got.Source != "p" || dropped == (len(got.Synced) > 0) || !dropped && (len(got.Synced) != 1 || got.Synced[0].At != time.Second || len(got.Synced[0].Words) != 1) {
			t.Fatalf("length %s, got %dms %s, synced=%d, dropped=%t", length, gotMS, err, len(got.Synced), dropped)
		}
	})
}

func TestLookupBoundsEveryAttemptAndFollowsThePolicy(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		p := defaultPolicy
		p.fastTimeout = time.Duration(rapid.IntRange(1, 2).Draw(t, "fast")) * time.Millisecond
		p.slowTimeout = time.Duration(rapid.IntRange(1, 3).Draw(t, "slow")) * time.Millisecond
		duration := time.Duration(rapid.OneOf(rapid.Just(0), rapid.IntRange(1, 600)).Draw(t, "duration")) * time.Second
		var requests []dux.Request
		overran := 0
		fetch := func(ctx context.Context, r dux.Request) (*dux.Result, error) {
			if n := len(requests); r.CacheOnly && n > 0 && !requests[n-1].CacheOnly {
				overran++ // reads what the attempt that ran out of time left in the cache
				if want := requests[n-1]; r.Duration != want.Duration || !slices.Equal(r.Providers, want.Providers) {
					t.Fatalf("after %+v the lookup read the cache for %+v", want, r)
				}
				return &dux.Result{}, nil
			}
			requests = append(requests, r)
			if r.CacheOnly {
				if _, ok := ctx.Deadline(); ok {
					t.Fatal("a cache-only attempt got a deadline")
				}
				return &dux.Result{}, nil
			}
			limit := p.fastTimeout
			if len(r.Providers) == 1 && r.Providers[0] == dux.KuGou {
				limit = p.slowTimeout
			}
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) > limit {
				t.Fatalf("attempt deadline = %s, want at most %s", time.Until(deadline), limit)
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(limit + time.Second):
				t.Fatalf("an attempt held the lookup past %s", limit)
			}
			return nil, nil
		}
		got, err := lookup(context.Background(), fetch, lyrics.Query{Title: "T", Artist: "A", Duration: duration}, p)
		want := 4
		if duration > 0 {
			want = 8
		}
		if err == nil || got.Source != "" || got.Plain != "" || len(got.Synced) != 0 || len(requests) != want || overran != want/2 {
			t.Fatalf("lookup = %#v, %v, %d attempts, %d read again; want %d attempts, half read again", got, err, len(requests), overran, want)
		}
		var fastDur, slowDur []time.Duration
		sawSlow, sawNet := false, false
		for i, r := range requests {
			if r.Title != "T" || r.Artist != "A" || r.Duration != 0 && r.Duration != duration || r.CacheOnly && sawNet || r.CacheOnly != (i < want/2) {
				t.Fatalf("attempt %d = %+v", i, r)
			}
			if r.CacheOnly {
				continue
			}
			sawNet = true
			switch {
			case len(r.Providers) == 1 && r.Providers[0] == dux.KuGou:
				sawSlow = true
				slowDur = append(slowDur, r.Duration)
			case sawSlow:
				t.Fatal("a fast provider ran after KuGou")
			default:
				fastDur = append(fastDur, r.Duration)
			}
		}
		wantFast, wantSlow := []time.Duration{0}, []time.Duration{0}
		if duration > 0 {
			wantFast, wantSlow = []time.Duration{0, duration}, []time.Duration{duration, 0}
		}
		if !slices.Equal(fastDur, wantFast) || !slices.Equal(slowDur, wantSlow) {
			t.Fatalf("fast attempts with %v, slow with %v", fastDur, slowDur)
		}
	})
}

func TestAHangingProviderHidesNothingTheOthersFound(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		// What each provider has: nothing, plain text, lines or words. One of
		// them hangs, so the engine answers no attempt that asks it.
		kinds := map[dux.Provider]int{}
		best := rankNone
		hangs := rapid.SampledFrom(defaultPolicy.fast).Draw(rt, "hangs")
		for _, p := range append(slices.Clone(defaultPolicy.fast), defaultPolicy.slow...) {
			if p != hangs {
				kinds[p] = rapid.IntRange(rankNone, rankWord).Draw(rt, string(p))
				best = max(best, kinds[p])
			}
		}
		fastHasWords := false
		for _, p := range defaultPolicy.fast {
			fastHasWords = fastHasWords || kinds[p] == rankWord
		}
		synctest.Test(t, func(*testing.T) {
			var mu sync.Mutex
			cached := map[dux.Provider]bool{}
			asked := 0
			fetch := func(ctx context.Context, r dux.Request) (*dux.Result, error) {
				if !r.CacheOnly {
					mu.Lock()
					asked++
					for _, p := range r.Providers {
						cached[p] = p != hangs
					}
					mu.Unlock()
					if slices.Contains(r.Providers, hangs) {
						<-ctx.Done()
						return nil, ctx.Err()
					}
				}
				mu.Lock()
				defer mu.Unlock()
				pick := &dux.Result{}
				for _, p := range r.Providers {
					if !cached[p] || kinds[p] <= rank(convert(pick)) {
						continue
					}
					pick = &dux.Result{Found: true, Source: p, Lyrics: dux.Lyrics{Plain: "text"}}
					if kinds[p] >= rankLine {
						pick.Synced = []dux.Line{{Start: 1, Text: "text"}}
					}
					if kinds[p] == rankWord {
						pick.Synced[0].Words = []dux.Word{{Start: 1, Text: "text"}}
					}
				}
				return pick, nil
			}
			got, err := Lookup(context.Background(), fetch, lyrics.Query{Title: "T", Artist: "A", Duration: time.Minute})
			if rank(got) != best || best > rankNone && err != nil {
				rt.Fatalf("%s hangs, the others have %v: lookup = %#v, %v", hangs, kinds, got, err)
			}
			if fastHasWords && asked != 1 {
				rt.Fatalf("%s hangs, the others have %v: asked %d times", hangs, kinds, asked)
			}
		})
	})
}

func TestGarbageProviderResponsesNeverPanic(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		query := lyrics.Query{Title: rapid.String().Draw(t, "title"), Artist: rapid.String().Draw(t, "artist"), Album: rapid.String().Draw(t, "album"), Duration: time.Duration(rapid.Int64Range(-1_000_000, 1_000_000).Draw(t, "duration")) * time.Millisecond}
		var res *dux.Result
		if rapid.Bool().Draw(t, "nil") {
			res = nil
		} else {
			res = &dux.Result{
				Found: rapid.Bool().Draw(t, "found"), Source: dux.Provider(rapid.String().Draw(t, "source")), Attribution: dux.Attribution{Name: rapid.String().Draw(t, "attribution")},
				Lyrics: dux.Lyrics{Plain: rapid.String().Draw(t, "plain"), DurationMS: rapid.Int64().Draw(t, "ms"), Synced: rapid.SliceOfN(rapid.Custom(func(t *rapid.T) dux.Line {
					return dux.Line{Start: dux.Seconds(rapid.Float64Range(-1e6, 1e6).Draw(t, "start")), Text: rapid.String().Draw(t, "text"), Words: rapid.SliceOfN(rapid.Custom(func(t *rapid.T) dux.Word {
						return dux.Word{Start: dux.Seconds(rapid.Float64Range(-1e6, 1e6).Draw(t, "wstart")), Text: rapid.String().Draw(t, "wtext")}
					}), 0, 3).Draw(t, "words")}
				}), 0, 3).Draw(t, "synced")},
			}
		}
		got, err := Lookup(context.Background(), func(context.Context, dux.Request) (*dux.Result, error) { return res, nil }, query)
		if err != nil || (res == nil || !res.Found) && (got.Source != "" || got.Plain != "" || len(got.Synced) != 0) {
			t.Fatalf("Lookup = %#v, %v", got, err)
		}
	})
}
