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
	// Stamp names this version of the queue, for the Place saved beside it.
	Stamp uint64 `json:"stamp,omitempty"`
}

// Place is where playback is in the queue saved last. It has a file of its
// own, so a moved position does not write the whole queue again.
type Place struct {
	Stamp    uint64        `json:"stamp"`
	Index    int           `json:"index"`
	VideoID  string        `json:"videoId"`
	Position time.Duration `json:"position"`
	Episodes []Episode     `json:"episodes,omitempty"`
}

func placePath(path string) string { return strings.TrimSuffix(path, ".json") + "-position.json" }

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
	return s.at(loadPlace(placePath(path))).sanitize()
}

func loadPlace(path string) Place {
	var p Place
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &p)
	}
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("reading the playback position: %v", err)
		}
		return Place{}
	}
	return p
}

// at is s moved to p. A place saved for another queue leaves s where it was
// when its own file was written.
func (s State) at(p Place) State {
	if p.Stamp == 0 || p.Stamp != s.Stamp || p.Index < 0 || p.Index >= len(s.Items) || s.Items[p.Index].VideoID != p.VideoID {
		return s
	}
	s.Index, s.Position, s.Episodes = p.Index, p.Position, p.Episodes
	return s
}

func save(path string, v any) error {
	data, err := json.Marshal(v)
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
	queue *State // waits to be written, before place
	place *Place
}

// Save writes the whole queue.
func (w *Writer) Save(s State) {
	if w.Path == "" {
		return
	}
	s.Items, s.Episodes = slices.Clone(s.Items), slices.Clone(s.Episodes)
	s.Stamp = rand.Uint64()
	w.mu.Lock()
	w.stamp, w.queue, w.place = s.Stamp, &s, nil
	w.mu.Unlock()
	w.schedule()
}

// SavePlace writes only the place in the queue that Save got last. The index
// counts from the first song of that queue.
func (w *Writer) SavePlace(p Place) {
	if w.Path == "" {
		return
	}
	p.Episodes = slices.Clone(p.Episodes)
	w.mu.Lock()
	p.Stamp = w.stamp
	w.place = &p
	w.mu.Unlock()
	w.schedule()
}

func (w *Writer) schedule() {
	path := w.Path
	w.Writer.Save(writeDelay, "saving playback state", func() error { return w.write(path) })
}

func (w *Writer) write(path string) error {
	w.mu.Lock()
	queue, place := w.queue, w.place
	w.queue, w.place = nil, nil
	w.mu.Unlock()
	if queue != nil {
		if err := save(path, queue); err != nil {
			// The places to come belong to this queue, so the next write
			// tries it again.
			w.mu.Lock()
			if w.queue == nil {
				w.queue = queue
			}
			w.mu.Unlock()
			return err
		}
	}
	if place == nil {
		return nil
	}
	return save(placePath(path), place)
}
