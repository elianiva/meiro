package lastfm

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/elianiva/meiro/internal/fsutil"
)

const (
	MaxPending = 2000
	MaxAge     = 13 * 24 * time.Hour
)

type stored struct {
	Artist          string `json:"artist"`
	Title           string `json:"title"`
	Album           string `json:"album,omitempty"`
	DurationSeconds int    `json:"duration,omitempty"`
	StartedUnix     int64  `json:"started"`
	Chosen          bool   `json:"chosen,omitempty"`
}

func store(s Scrobble) stored {
	return stored{s.Artist, s.Title, s.Album, int(s.Duration / time.Second), s.Started.Unix(), s.Chosen}
}

func (s stored) scrobble() Scrobble {
	return Scrobble{
		Track:   Track{Artist: s.Artist, Title: s.Title, Album: s.Album, Duration: time.Duration(s.DurationSeconds) * time.Second},
		Started: time.Unix(s.StartedUnix, 0),
		Chosen:  s.Chosen,
	}
}

type Outbox struct {
	path string

	mu    sync.Mutex
	items []stored
	// gone counts the plays that left the front, other than with Done, since
	// the last Batch.
	gone   int
	writer fsutil.Writer
}

func OpenOutbox(path string) *Outbox {
	o := &Outbox{path: path}
	if path == "" {
		return o
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("last.fm: reading pending scrobbles: %v", err)
		}
		return o
	}
	if err := json.Unmarshal(data, &o.items); err != nil {
		log.Printf("last.fm: pending scrobbles in %s are not readable, starting fresh: %v", path, err)
		o.items = nil
	}
	return o
}

func (o *Outbox) Add(s Scrobble) {
	o.mu.Lock()
	o.items = append(o.items, store(s))
	if over := len(o.items) - MaxPending; over > 0 {
		o.items = slices.Delete(o.items, 0, over)
		o.gone += over
	}
	o.changedLocked()
	o.mu.Unlock()
}

func (o *Outbox) Len() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.items)
}

// Batch returns the oldest plays, and how many plays that an earlier Batch may
// have returned left the outbox since, because they were too old or too many.
func (o *Outbox) Batch(now time.Time) (batch []Scrobble, gone int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	cutoff := now.Add(-MaxAge).Unix()
	if n := len(o.items); n > 0 {
		o.items = slices.DeleteFunc(o.items, func(s stored) bool { return s.StartedUnix < cutoff })
		if len(o.items) != n {
			o.gone += n - len(o.items)
			o.changedLocked()
		}
	}
	batch = make([]Scrobble, 0, min(len(o.items), MaxBatch))
	for _, s := range o.items[:min(len(o.items), MaxBatch)] {
		batch = append(batch, s.scrobble())
	}
	gone, o.gone = o.gone, 0
	return batch, gone
}

// Done removes the first n plays of the last Batch. Some of them may have left
// already, when a play came while the outbox was full.
func (o *Outbox) Done(n int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n = min(n-o.gone, len(o.items))
	o.gone = 0
	if n <= 0 {
		return
	}
	o.items = slices.Delete(o.items, 0, n)
	o.changedLocked()
}

func (o *Outbox) Clear() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.items) == 0 {
		return
	}
	o.items = nil
	o.changedLocked()
}

func (o *Outbox) changedLocked() {
	if o.path != "" {
		o.writer.Save(0, "last.fm: saving pending scrobbles", o.save)
	}
}

func (o *Outbox) save() error {
	o.mu.Lock()
	items := slices.Clone(o.items)
	o.mu.Unlock()
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(o.path, data, 0o600)
}

func (o *Outbox) Wait() { o.writer.Wait() }
