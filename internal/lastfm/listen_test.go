package lastfm

import (
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestListenQualifiesAtItsThreshold(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	tear.Check(t, func(t *tear.T) {
		total := time.Duration(tear.OneOf(tear.SampledFrom([]int{0, 30, 31, 180, 480, 481}), tear.IntRange(0, 600)).Draw(t, "total")) * time.Second
		l := NewListen(Track{Artist: "A", Title: "T"}, tear.Bool().Draw(t, "chosen"))
		qualified := 0
		for i := 1; i <= 600; i++ {
			if e := l.Observe(start.Add(time.Duration(i)*time.Second), time.Duration(i)*time.Second, total); e == Qualified {
				qualified++
				need, ok := time.Duration(0), total > MinTrack
				if ok {
					need = min(total/2, MaxThreshold)
				}
				if !ok || l.Listened() < need || l.Listened()-time.Second >= need {
					t.Fatalf("qualified after %s of a %s track", l.Listened(), total)
				}
			}
		}
		want := 0
		if total > MinTrack {
			want = 1
		}
		if qualified != want {
			t.Fatalf("qualified %d times for a %s track, want %d", qualified, total, want)
		}
	})
}

func TestListenCreditsOnlyForwardPlayback(t *testing.T) {
	const step = 250 * time.Millisecond
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	tear.Check(t, func(t *tear.T) {
		total := time.Duration(tear.SampledFrom([]int{0, 30, 60, 180, 480}).Draw(t, "total")) * time.Second
		l := NewListen(Track{Title: "T"}, tear.Bool().Draw(t, "chosen"))
		if tear.Bool().Draw(t, "named") {
			l.Track = Track{Artist: "A", Title: "T"}
		}
		now, pos := start, time.Duration(0)
		var listened time.Duration
		var startedAt time.Time
		linked, begun, confirmed, scrobbled := false, false, false, false
		observe := func(played time.Duration) {
			e := l.Observe(now, pos, total)
			if linked {
				listened += played
			}
			linked = true
			if !begun {
				begun, startedAt = true, now
			}
			want := Nothing
			if l.Track.Valid() {
				if !confirmed {
					confirmed, want = true, Started
				} else if !scrobbled && total > MinTrack {
					if need := min(total/2, MaxThreshold); listened >= need {
						scrobbled, want = true, Qualified
					}
				}
			}
			if l.Listened() != listened || l.Started() != startedAt {
				t.Fatalf("listened = %s, want %s; started = %s, want %s", l.Listened(), listened, l.Started(), startedAt)
			}
			if e != want {
				t.Fatalf("event = %v, want %v (listened %s of %s)", e, want, listened, total)
			}
		}
		t.Repeat(map[string]func(*tear.T){
			"play": func(t *tear.T) {
				for range tear.IntRange(1, 8).Draw(t, "steps") {
					now, pos = now.Add(step), pos+step
					observe(step)
				}
			},
			"wait": func(t *tear.T) {
				now = now.Add(time.Duration(tear.IntRange(3, 60).Draw(t, "wait")) * time.Second)
				linked = false
				if tear.Bool().Draw(t, "break") {
					l.Break()
				}
			},
			"stall": func(t *tear.T) {
				for range tear.IntRange(1, 8).Draw(t, "steps") {
					now = now.Add(step)
					observe(0)
				}
			},
			"seek": func(t *tear.T) {
				pos = time.Duration(tear.IntRange(0, 300).Draw(t, "to")) * time.Second
				l.Break()
				linked = false
			},
			"jump": func(t *tear.T) {
				pos += time.Duration(tear.IntRange(1, 60).Draw(t, "jump")) * time.Second
				linked = false
			},
			"name": func(t *tear.T) {
				if l.Track.Valid() {
					t.Skip()
				}
				l.Track = Track{Artist: "A", Title: "T"}
			},
			"learn": func(t *tear.T) {
				total = time.Duration(tear.SampledFrom([]int{30, 60, 180, 480}).Draw(t, "total")) * time.Second
			},
		})
	})
}
