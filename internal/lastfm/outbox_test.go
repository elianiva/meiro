package lastfm

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestOutboxKeepsNewestPlaysWithinTheCapAndWindow(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	tear.Check(t, func(t *tear.T) {
		o, model := &Outbox{}, []Scrobble(nil)
		plays := tear.SampledFrom([]int{0, 2, MaxPending - 1, MaxPending, MaxPending + 3}).Draw(t, "plays")
		for _, age := range tear.SliceOfN(tear.IntRange(-3600, 15*24*3600), plays, plays).Draw(t, "ages") {
			s := Scrobble{Track: Track{Artist: "A", Title: "t"}, Started: now.Add(-time.Duration(age) * time.Second)}
			o.Add(s)
			model = append(model, s)
			model = model[max(0, len(model)-MaxPending):]
		}
		batch, _ := o.Batch(now)
		if kept := slices.DeleteFunc(model, func(s Scrobble) bool { return s.Started.Unix() < now.Add(-MaxAge).Unix() }); o.Len() != len(kept) || !slices.EqualFunc(batch, kept[:min(len(kept), MaxBatch)], func(a, b Scrobble) bool { return a.Started.Equal(b.Started) }) {
			t.Fatalf("batch = %d, len = %d; kept = %d", len(batch), o.Len(), len(kept))
		}
	})
}

func TestOutboxToleratesBadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pending.json")
	tear.Check(t, func(t *tear.T) {
		_ = os.WriteFile(path, []byte("{nope"+tear.String().Draw(t, "garbage")), 0o600)
		o := OpenOutbox(path)
		o.Add(Scrobble{Track: Track{Artist: "A", Title: "x"}, Started: time.Unix(1_700_000_000, 0)})
		o.Wait()
		saved, _ := OpenOutbox(path).Batch(time.Unix(1_700_000_100, 0))
		if o.Len() != 1 || len(saved) != 1 || saved[0].Title != "x" {
			t.Fatalf("bad file left %d plays in the outbox", o.Len())
		}
	})
}
