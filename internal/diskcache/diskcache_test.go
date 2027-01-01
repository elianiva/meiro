package diskcache

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestBlobsRoundTripAcrossReopen(t *testing.T) {
	tear.Check(t, func(rt *tear.T) {
		dir, limit, key, blob := t.TempDir(), tear.Int64Range(1, 32).Draw(rt, "limit"), tear.StringN(1, 5, 8).Draw(rt, "key"), tear.SliceOfN(tear.Byte(), 0, 36).Draw(rt, "blob")
		c, _ := Open(dir, limit)
		c.Put(key, blob)
		reopened, _ := Open(dir, limit)
		for _, got := range []*Cache{c, reopened} {
			data, ok := got.Get(key)
			if want := int64(len(blob)) <= limit; ok != want || got.Has(key) != want || (want && string(data) != string(blob)) {
				rt.Fatalf("Get(%q) = %q, %v; want %q, %v", key, data, ok, blob, want)
			}
		}
	})
}

func TestTrimDropsTheOldestFilesFirst(t *testing.T) {
	tear.Check(t, func(rt *tear.T) {
		dir, age, size, limit := t.TempDir(), tear.Permutation([]string{"a", "b", "c"}).Draw(rt, "age"), tear.Int64Range(1, 3).Draw(rt, "size"), tear.Int64Range(1, 9).Draw(rt, "limit")
		for i, k := range age {
			path := filepath.Join(dir, name(k))
			if err := errors.Join(os.WriteFile(path, make([]byte, size), 0o600), os.Chtimes(path, time.Unix(int64(i), 0), time.Unix(int64(i), 0))); err != nil {
				rt.Fatal(err)
			}
		}
		c, _ := Open(dir, limit)
		for i, k := range age {
			if _, ok := c.Get(k); ok != (int64(3-i)*size <= limit) {
				rt.Fatalf("key %q present = %v, want kept = %v", k, ok, int64(3-i)*size <= limit)
			}
		}
	})
}
