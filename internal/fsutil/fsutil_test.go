package fsutil

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestWriterKeepsTheLastSaveMadeDuringAWrite(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		delay := tear.SampledFrom([]time.Duration{0, time.Hour}).Draw(t, "delay")
		saves := tear.IntRange(0, 5).Draw(t, "saves")
		var failure error
		if tear.Bool().Draw(t, "fails") {
			failure = errors.New("disk full")
		}
		var w Writer
		if w.Pending() {
			t.Fatal("a new writer is pending")
		}
		w.Wait()

		var wrote []int
		started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{}, 2)
		wait := func() { w.Wait(); done <- struct{}{} }
		within := func(ch <-chan struct{}, what string) {
			select {
			case <-ch:
			case <-time.After(10 * time.Second):
				t.Fatalf("%s took too long", what)
			}
		}
		w.Save(delay, "test", func() error {
			close(started)
			<-release
			wrote = append(wrote, 0)
			return failure
		})
		go wait()
		within(started, "starting the first write")
		want := []int{0}
		for i := range saves {
			w.Save(delay, "test", func() error { wrote = append(wrote, i+1); return nil })
			want = []int{0, i + 1}
		}
		go wait()
		pending := w.Pending()
		returned := len(done)
		close(release)
		within(done, "the first Wait")
		within(done, "the second Wait")
		if !pending || returned != 0 || w.Pending() || !slices.Equal(wrote, want) {
			t.Fatalf("wrote %v, want %v; pending during the write %t, after it %t; %d waits returned early", wrote, want, pending, w.Pending(), returned)
		}
	})
}
