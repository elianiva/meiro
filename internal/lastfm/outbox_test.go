package lastfm

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func TestOutboxKeepsNewestPlaysWithinTheCapAndWindow(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	rapid.Check(t, func(t *rapid.T) {
		o, model := &Outbox{}, []Scrobble(nil)
		for range rapid.SampledFrom([]int{0, 2, MaxPending - 1, MaxPending, MaxPending + 3}).Draw(t, "plays") {
			s := Scrobble{Track: Track{Artist: "A", Title: "t"}, Started: now.Add(-time.Duration(rapid.IntRange(-3600, 15*24*3600).Draw(t, "age")) * time.Second)}
			o.Add(s)
			model = append(model, s)
			model = model[max(0, len(model)-MaxPending):]
		}
		if kept, batch := slices.DeleteFunc(model, func(s Scrobble) bool { return s.Started.Unix() < now.Add(-MaxAge).Unix() }), o.Batch(now); o.Len() != len(kept) || !slices.EqualFunc(batch, kept[:min(len(kept), MaxBatch)], func(a, b Scrobble) bool { return a.Started.Equal(b.Started) }) {
			t.Fatalf("batch = %d, len = %d; kept = %d", len(batch), o.Len(), len(kept))
		}
	})
}

func TestOutboxToleratesBadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pending.json")
	rapid.Check(t, func(t *rapid.T) {
		_ = os.WriteFile(path, []byte("{nope"+rapid.String().Draw(t, "garbage")), 0o600)
		o := OpenOutbox(path)
		o.Add(Scrobble{Track: Track{Artist: "A", Title: "x"}, Started: time.Unix(1_700_000_000, 0)})
		o.Wait()
		if o.Len() != 1 || OpenOutbox(path).Len() != 1 || OpenOutbox(path).Batch(time.Unix(1_700_000_100, 0))[0].Title != "x" {
			t.Fatalf("bad file left %d plays in the outbox", o.Len())
		}
	})
}
