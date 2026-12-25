package credits

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"slices"
	"sync"

	"github.com/elianiva/meiro/internal/fsutil"
)

const MaxEntries = 5000

type Credits struct {
	Artist string `json:"artist"`
	Album  string `json:"album,omitempty"`
}

type entry struct {
	ID string `json:"id"`
	Credits
}

type Cache struct {
	path string

	mu     sync.Mutex
	known  map[string]Credits
	order  []string
	writer fsutil.Writer
}

func Open(path string) *Cache {
	c := &Cache{path: path, known: map[string]Credits{}}
	if path == "" {
		return c
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("credits: reading %s: %v", path, err)
		}
		return c
	}
	var entries []entry
	if err := json.Unmarshal(data, &entries); err != nil {
		log.Printf("credits: %s is not readable, starting fresh: %v", path, err)
		return c
	}
	for _, e := range entries {
		c.putLocked(e.ID, e.Credits)
	}
	return c
}

func (c *Cache) Get(id string) (Credits, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	got, ok := c.known[id]
	return got, ok
}

func (c *Cache) Put(id string, credits Credits) {
	if id == "" || credits.Artist == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.known == nil {
		c.known = map[string]Credits{}
	}
	if c.known[id] == credits {
		return
	}
	c.putLocked(id, credits)
	c.changedLocked()
}

func (c *Cache) putLocked(id string, credits Credits) {
	if _, ok := c.known[id]; ok {
		c.order = slices.DeleteFunc(c.order, func(have string) bool { return have == id })
	}
	c.known[id] = credits
	c.order = append(c.order, id)
	for len(c.order) > MaxEntries {
		delete(c.known, c.order[0])
		c.order = c.order[1:]
	}
}

func (c *Cache) changedLocked() {
	if c.path != "" {
		c.writer.Save(0, "credits: saving", c.save)
	}
}

func (c *Cache) save() error {
	c.mu.Lock()
	entries := make([]entry, 0, len(c.order))
	for _, id := range c.order {
		entries = append(entries, entry{id, c.known[id]})
	}
	c.mu.Unlock()
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(c.path, data, 0o600)
}

func (c *Cache) Wait() { c.writer.Wait() }
