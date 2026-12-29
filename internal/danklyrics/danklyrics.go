// Package danklyrics adapts the dux-go lyrics engine to Meiro's lyrics types.
package danklyrics

import (
	"cmp"
	"context"
	"strings"
	"time"

	dux "github.com/duxlabs-dev/dux-go/lyrics"

	"github.com/elianiva/meiro/internal/lyrics"
)

const userAgent = "Meiro (https://github.com/elianiva/meiro)"

// policy says which providers to try, in which tiers, and how long each
// network attempt may take. YouTube Music is left out: Meiro already asks it by
// video ID, which is more precise than a title search. KuGou is the slow tier.
type policy struct {
	fast, slow               []dux.Provider
	fastTimeout, slowTimeout time.Duration
}

var defaultPolicy = policy{
	fast:        []dux.Provider{dux.BetterLyrics, dux.Unison, dux.LyricsPlus, dux.LRCLIB},
	slow:        []dux.Provider{dux.KuGou},
	fastTimeout: 1200 * time.Millisecond,
	slowTimeout: 2500 * time.Millisecond,
}

// attempt is one pass over a provider set with one duration.
type attempt struct {
	duration  time.Duration
	providers []dux.Provider
	cacheOnly bool
	timeout   time.Duration
}

// Fetcher asks the engine for one attempt. It is a function so a lookup can be
// tested without the engine's cache and rate limiter.
type Fetcher func(ctx context.Context, request dux.Request) (*dux.Result, error)

// Source returns a lyrics source that asks the fast providers without the
// track's length, then with it, and only then the slow provider. The engine
// keeps a disk cache and limits its request rate.
func Source(cacheDir string) lyrics.Source {
	client := dux.New(dux.Options{CacheDir: cacheDir, UserAgent: userAgent})
	return func(ctx context.Context, q lyrics.Query) (lyrics.Result, error) {
		return Lookup(ctx, client.Lookup, q)
	}
}

// Lookup walks the default policy's attempt table and keeps the highest-ranked
// result: word over line over plain. A cache-only pass over both provider sets
// comes first so a repeat listen never touches the network. The engine keys
// some providers by length and some by artist and title, so a miss without the
// length can still be a hit with it. KuGou is tried last because its requests
// take about a second. Line-synced lyrics go to lyrics.Early while the lookup goes
// on for word-synced ones.
func Lookup(ctx context.Context, fetch Fetcher, q lyrics.Query) (lyrics.Result, error) {
	return lookup(ctx, fetch, q, defaultPolicy)
}

func lookup(ctx context.Context, fetch Fetcher, q lyrics.Query, p policy) (lyrics.Result, error) {
	attempts := []attempt{{duration: 0, providers: p.fast, cacheOnly: true}}
	if q.Duration > 0 {
		attempts = append(attempts, attempt{duration: q.Duration, providers: p.fast, cacheOnly: true})
	}
	attempts = append(attempts, attempt{duration: 0, providers: p.slow, cacheOnly: true})
	if q.Duration > 0 {
		attempts = append(attempts, attempt{duration: q.Duration, providers: p.slow, cacheOnly: true})
	}
	attempts = append(attempts, attempt{duration: 0, providers: p.fast, timeout: p.fastTimeout})
	if q.Duration > 0 {
		// KuGou's length-keyed cache answers much faster when it has the track,
		// so the slow tier tries the length before the broad search.
		attempts = append(attempts,
			attempt{duration: q.Duration, providers: p.fast, timeout: p.fastTimeout},
			attempt{duration: q.Duration, providers: p.slow, timeout: p.slowTimeout})
	}
	attempts = append(attempts, attempt{duration: 0, providers: p.slow, timeout: p.slowTimeout})
	var best lyrics.Result
	bestRank := rankNone
	var lastErr error
	early := false
	for _, a := range attempts {
		// Only words replace lines, so the lyrics on screen change at most once.
		// Plain text waits for the end: timed lines in its place would move all
		// of it under the reader.
		if !early && !a.cacheOnly && bestRank == rankLine {
			early = true
			lyrics.Early(ctx, best)
		}
		got, err := ask(ctx, fetch, dux.Request{Title: q.Title, Artist: q.Artist, Album: q.Album, Duration: a.duration, Providers: a.providers, CacheOnly: a.cacheOnly}, a.timeout, func(got *dux.Result) bool {
			return !timedForAnotherRecording(got, q.Duration) && rank(convert(got)) == rankWord
		})
		if err != nil {
			if ctx.Err() != nil {
				return lyrics.Result{}, ctx.Err()
			}
			lastErr = err
			continue
		}
		candidate := convert(got)
		if timedForAnotherRecording(got, q.Duration) {
			candidate.Synced = nil
		}
		if r := rank(candidate); r > bestRank {
			best, bestRank = candidate, r
		}
		if bestRank == rankWord {
			break
		}
	}
	if bestRank == rankNone && lastErr != nil {
		return lyrics.Result{}, lastErr
	}
	return best, nil
}

// patience is how long an attempt waits for every provider before it looks at
// what the others found. In a sample, 43 of 49 rounds of the fast ones ended
// within 440 ms, so the engine still picks among all of them in most.
const patience = 500 * time.Millisecond

// ask makes one attempt. The engine answers only once every provider did, or
// with an error when the timeout comes first, but it caches what each one found
// at once. So when a provider hangs, the cache has the answers of the others.
func ask(ctx context.Context, fetch Fetcher, request dux.Request, timeout time.Duration, enough func(*dux.Result) bool) (*dux.Result, error) {
	if request.CacheOnly {
		return fetch(ctx, request)
	}
	attemptCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type answer struct {
		got *dux.Result
		err error
	}
	answers := make(chan answer, 1)
	go func() {
		got, err := fetch(attemptCtx, request)
		answers <- answer{got, err}
	}()
	cached := request
	cached.CacheOnly = true
	look := time.NewTicker(patience)
	defer look.Stop()
	for {
		select {
		case a := <-answers:
			if a.err != nil && attemptCtx.Err() != nil {
				if got, err := fetch(ctx, cached); err == nil && got != nil && got.Found {
					return got, nil
				}
			}
			return a.got, a.err
		case <-look.C:
			if got, err := fetch(ctx, cached); err == nil && enough(got) {
				return got, nil
			}
		}
	}
}

const (
	rankNone = iota
	rankPlain
	rankLine
	rankWord
)

func rank(result lyrics.Result) int {
	switch {
	case hasWords(result.Synced):
		return rankWord
	case len(result.Synced) > 0:
		return rankLine
	case strings.TrimSpace(result.Plain) != "":
		return rankPlain
	}
	return rankNone
}

func hasWords(lines []lyrics.Line) bool {
	for _, line := range lines {
		if len(line.Words) > 0 {
			return true
		}
	}
	return false
}

const durationSlack = 8 * time.Second

func timedForAnotherRecording(got *dux.Result, length time.Duration) bool {
	if got == nil || length <= 0 || got.DurationMS <= 0 {
		return false
	}
	gap := time.Duration(got.DurationMS)*time.Millisecond - length
	return max(gap, -gap) > durationSlack
}

func convert(got *dux.Result) lyrics.Result {
	if got == nil || !got.Found {
		return lyrics.Result{}
	}
	result := lyrics.Result{Plain: strings.TrimSpace(got.Plain), Source: sourceName(got)}
	for _, line := range got.Synced {
		converted := lyrics.Line{At: line.Start.Duration(), Text: line.Text}
		for _, word := range line.Words {
			converted.Words = append(converted.Words, lyrics.Word{At: word.Start.Duration(), Text: word.Text})
		}
		result.Synced = append(result.Synced, converted)
	}
	return result
}

// sourceName names the provider, and who submitted the lyrics to it when the
// provider credits them.
func sourceName(got *dux.Result) string {
	name := cmp.Or(got.Attribution.Name, string(got.Source))
	if got.Attribution.Contributor != "" {
		name += ", submitted by " + got.Attribution.Contributor
	}
	return name
}
