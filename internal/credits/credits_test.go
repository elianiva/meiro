package credits

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

func TestBadFileReadsEmptyAndEntriesRoundTrip(t *testing.T) {
	tear.Check(t, func(rt *tear.T) {
		path, id, crd := filepath.Join(t.TempDir(), "credits.json"), tear.StringN(1, 5, 8).Draw(rt, "id"), tear.SampledFrom([]Credits{{Artist: "A"}, {Artist: "B", Album: "C"}}).Draw(rt, "credits")
		if err := os.WriteFile(path, []byte("{"+tear.String().Draw(rt, "bad")), 0o600); err != nil {
			rt.Fatal(err)
		}
		if c := Open(path); len(c.known) != 0 {
			rt.Fatalf("bad file opened with Len %d", len(c.known))
		}
		got := func() *Cache { c := Open(path); c.Put(id, crd); c.Wait(); return Open(path) }()
		if v, ok := got.Get(id); !ok || v != crd || len(got.known) != 1 {
			rt.Fatalf("Get(%q) = %+v, %v; Len = %d, want %+v", id, v, ok, len(got.known), crd)
		}
	})
}

func TestOldestEntriesGoFirstAndUpdatesRenew(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		c := &Cache{}
		for i := range MaxEntries {
			c.Put(strconv.Itoa(i), Credits{Artist: "x"})
		}
		renew := strconv.Itoa(tear.IntRange(0, MaxEntries-1).Draw(t, "renew"))
		c.Put(renew, Credits{Artist: "renewed"})
		c.Put("new", Credits{Artist: "x"})
		v, renewedOK := c.Get(renew)
		dropped := "0"
		if renew == "0" {
			dropped = "1"
		}
		if _, droppedOK := c.Get(dropped); droppedOK || !renewedOK || v.Artist != "renewed" || len(c.known) != MaxEntries {
			t.Fatalf("renew=%s: dropped stayed = %v, renewed = %+v, %v, Len = %d", renew, droppedOK, v, renewedOK, len(c.known))
		}
	})
}
