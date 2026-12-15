package lastfm

import (
	"testing"
	"time"

	"pgregory.net/rapid"
)

func TestListenQualifiesAtItsThreshold(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	rapid.Check(t, func(t *rapid.T) {
		total := time.Duration(rapid.OneOf(rapid.SampledFrom([]int{0, 30, 31, 180, 480, 481}), rapid.IntRange(0, 600)).Draw(t, "total")) * time.Second
		l := NewListen(Track{Artist: "A", Title: "T"}, rapid.Bool().Draw(t, "chosen"))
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
	rapid.Check(t, func(t *rapid.T) {
		total := time.Duration(rapid.SampledFrom([]int{0, 30, 60, 180, 480}).Draw(t, "total")) * time.Second
		l := NewListen(Track{Title: "T"}, rapid.Bool().Draw(t, "chosen"))
		if rapid.Bool().Draw(t, "named") {
			l.Track = Track{Artist: "A", Title: "T"}
		}
		now, pos := start, time.Duration(0)
		var listened, lastPos time.Duration
		var lastAt, startedAt time.Time
		haveLast, begun, confirmed, scrobbled := false, false, false, false
		observe := func() Event {
			e := l.Observe(now, pos, total)
			if haveLast {
				wait, moved := now.Sub(lastAt), pos-lastPos
				if wait > 0 && wait <= 2*time.Second && moved >= 0 && moved <= wait+500*time.Millisecond {
					listened += moved
				}
			}
			lastAt, lastPos, haveLast = now, pos, true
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
			return e
		}
		t.Repeat(map[string]func(*rapid.T){
			"play": func(t *rapid.T) {
				for range rapid.IntRange(1, 8).Draw(t, "steps") {
					now, pos = now.Add(step), pos+step
					observe()
				}
			},
			"wait": func(t *rapid.T) {
				now = now.Add(time.Duration(rapid.IntRange(3, 60).Draw(t, "wait")) * time.Second)
				if rapid.Bool().Draw(t, "break") {
					l.Break()
					haveLast = false
				}
			},
			"stall": func(t *rapid.T) {
				for range rapid.IntRange(1, 8).Draw(t, "steps") {
					now = now.Add(step)
					observe()
				}
			},
			"seek": func(t *rapid.T) {
				pos = time.Duration(rapid.IntRange(0, 300).Draw(t, "to")) * time.Second
				l.Break()
				haveLast = false
			},
			"jump": func(t *rapid.T) {
				pos += time.Duration(rapid.IntRange(1, 60).Draw(t, "jump")) * time.Second
			},
			"name": func(t *rapid.T) {
				if l.Track.Valid() {
					t.Skip()
				}
				l.Track = Track{Artist: "A", Title: "T"}
			},
			"learn": func(t *rapid.T) {
				total = time.Duration(rapid.SampledFrom([]int{30, 60, 180, 480}).Draw(t, "total")) * time.Second
			},
		})
	})
}
