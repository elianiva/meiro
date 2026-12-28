package playstate

import (
	"encoding/json"
	"errors"
	"log"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/elianiva/meiro/internal/fsutil"
	"github.com/elianiva/meiro/youtube"
)

const MaxEpisodes = 100

const MaxHistoryItems = 20

type State struct {
	Items        []youtube.MusicItem `json:"items"`
	Index        int                 `json:"index"`
	RecStart     int                 `json:"recStart"`
	PlayNext     string              `json:"playNext,omitempty"`
	Source       string              `json:"source,omitempty"`
	PlaylistMore string              `json:"playlistMore,omitempty"`
	Position     time.Duration       `json:"position,omitempty"`
	Dislikes     []string            `json:"dislikes,omitempty"`
	Episodes     []Episode           `json:"episodes,omitempty"`
	// Stamp names this write of the queue, for the position saved beside it.
	Stamp uint64 `json:"stamp,omitempty"`
}

// moved is how far the current song of the queue with the same stamp has
// played since that queue was written. It has a small file of its own, so a
// moved position does not write the whole queue again.
type moved struct {
	Stamp    uint64        `json:"stamp"`
	Position time.Duration `json:"position"`
}

func movedPath(path string) string { return strings.TrimSuffix(path, ".json") + "-position.json" }

type Episode struct {
	VideoID  string        `json:"videoId"`
	Position time.Duration `json:"position"`
}

func (s *State) Empty() bool { return len(s.Items) == 0 }

func (s State) Window() State {
	if s.Index <= MaxHistoryItems {
		return s
	}
	start := s.Index - MaxHistoryItems
	s.Items = s.Items[start:]
	s.Index -= start
	if s.RecStart >= 0 {
		s.RecStart = max(s.RecStart-start, 0)
		if s.RecStart >= len(s.Items) {
			s.RecStart = -1
		}
	}
	return s
}

func (s State) sanitize() State {
	var episodes []Episode
	for _, episode := range s.Episodes {
		if episode.VideoID != "" && episode.Position > 0 && len(episodes) < MaxEpisodes {
			episodes = append(episodes, episode)
		}
	}
	if s.Index < 0 || s.Index >= len(s.Items) || s.Items[s.Index].VideoID == "" {
		return State{Episodes: episodes}
	}
	out := State{Episodes: episodes}
	out.RecStart = -1
	for i, item := range s.Items {
		if item.VideoID == "" {
			continue
		}
		if i == s.Index {
			out.Index = len(out.Items)
		}
		if i == s.RecStart {
			out.RecStart = len(out.Items)
		}
		out.Items = append(out.Items, item)
	}
	if slices.ContainsFunc(out.Items, func(t youtube.MusicItem) bool { return t.VideoID == s.PlayNext }) {
		out.PlayNext = s.PlayNext
	}
	out.Source, out.PlaylistMore = s.Source, s.PlaylistMore
	for _, id := range s.Dislikes {
		if slices.ContainsFunc(out.Items, func(t youtube.MusicItem) bool { return t.VideoID == id }) {
			out.Dislikes = append(out.Dislikes, id)
		}
	}
	if s.Position > 0 {
		out.Position = s.Position
	}
	return out.Window()
}

func Load(path string) State {
	if path == "" {
		return State{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("reading playback state: %v", err)
		}
		return State{}
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		log.Printf("playback state in %s is not readable, starting empty: %v", path, err)
		return State{}
	}
	// Without a position saved for this very queue, its own is used.
	var m moved
	if data, err := os.ReadFile(movedPath(path)); err == nil && json.Unmarshal(data, &m) == nil && m.Stamp != 0 && m.Stamp == s.Stamp {
		s.Position = m.Position
	}
	return s.sanitize()
}

func (s State) save(path string) error {
	data, err := json.Marshal(s.Window())
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, data, 0o600)
}

const writeDelay = 2 * time.Second

type Writer struct {
	fsutil.Writer
	Path string

	mu    sync.Mutex
	stamp uint64 // of the queue saved last
	queue *State // until it is on disk
	moved *moved // in that queue, written after it
}

// Save writes the whole queue.
func (w *Writer) Save(s State) {
	if w.Path == "" {
		return
	}
	s.Items, s.Episodes = slices.Clone(s.Items), slices.Clone(s.Episodes)
	s.Stamp = rand.Uint64()
	w.mu.Lock()
	w.stamp, w.queue, w.moved = s.Stamp, &s, nil
	w.mu.Unlock()
	w.schedule()
}

// SavePosition writes only the position in the current song of the queue that
// Save got last.
func (w *Writer) SavePosition(position time.Duration) {
	if w.Path == "" {
		return
	}
	w.mu.Lock()
	w.moved = &moved{w.stamp, position}
	w.mu.Unlock()
	w.schedule()
}

func (w *Writer) schedule() {
	path := w.Path
	w.Writer.Save(writeDelay, "saving playback state", func() error { return w.write(path) })
}

func (w *Writer) write(path string) error {
	w.mu.Lock()
	queue, moved := w.queue, w.moved
	w.mu.Unlock()
	if queue != nil {
		// A queue that could not be written stays, for the next write to
		// try again before any position in it.
		if err := queue.save(path); err != nil {
			return err
		}
		w.mu.Lock()
		if w.queue == queue {
			w.queue = nil
		}
		w.mu.Unlock()
	}
	if moved == nil {
		return nil
	}
	data, err := json.Marshal(moved)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(movedPath(path), data, 0o600)
}
