package offline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/fsutil"
	"github.com/elianiva/meiro/internal/proc"
	"github.com/elianiva/meiro/youtube"
)

const (
	indexName = "downloads.json"
	// damagedPrefix starts the names of indexes that could not be read. While
	// one is there, audio the index does not list may still belong to the user.
	damagedPrefix = indexName + ".damaged-"
)

type Library struct {
	Songs       []Song       `json:"songs"`
	Collections []Collection `json:"collections"`

	index map[string]int
}

type Song struct {
	Item   youtube.MusicItem `json:"item"`
	File   string            `json:"file"`
	Single bool              `json:"single,omitempty"`
}

type Collection struct {
	Item   youtube.MusicItem `json:"item"`
	Tracks []string          `json:"tracks"`
}

func (c Collection) ID() string { return c.Item.Target().ID }

func Read(dir string) Library {
	proc.SweepStale(dir, nil, ".audio-")
	var lib Library
	data, err := os.ReadFile(filepath.Join(dir, indexName))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		log.Printf("reading downloads: %v", err)
		setAside(dir, nil)
		return lib
	default:
		if err := json.Unmarshal(data, &lib); err != nil {
			log.Printf("downloads index in %s is not readable, starting fresh: %v", dir, err)
			setAside(dir, data)
			return Library{}
		}
	}
	lib.reindex()
	lib.sweep(dir)
	return lib
}

// setAside keeps an index that could not be read out of the way of the next
// save, and with it stops sweep from deleting the audio it lists.
func setAside(dir string, data []byte) {
	index, aside := filepath.Join(dir, indexName), filepath.Join(dir, damagedPrefix+strconv.FormatInt(time.Now().UnixNano(), 10))
	err := os.Rename(index, aside)
	if err != nil {
		// Another program may hold the index open.
		err = os.WriteFile(aside, data, 0o600)
	}
	if err != nil {
		log.Printf("setting the damaged downloads index aside: %v", err)
		return
	}
	log.Printf("kept the damaged downloads index as %s; audio that no index lists stays while it is there", aside)
}

// sweep deletes audio that the index does not list, such as a download that
// finished just before a crash.
func (l *Library) sweep(dir string) {
	listed := make(map[string]bool, len(l.Songs))
	for _, song := range l.Songs {
		listed[song.File] = true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	if slices.ContainsFunc(entries, func(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), damagedPrefix) }) {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		key, _, _ := strings.Cut(name, ".")
		if entry.IsDir() || listed[name] || len(key) != sha256.Size*2 {
			continue
		}
		if _, err := hex.DecodeString(key); err != nil {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			log.Printf("removing unlisted download %s: %v", name, err)
		}
	}
}

func Write(dir string, lib Library) error {
	data, err := json.Marshal(lib)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(dir, indexName), data, 0o600)
}

func (l *Library) reindex() {
	l.index = make(map[string]int, len(l.Songs))
	for i, song := range l.Songs {
		l.index[song.Item.VideoID] = i
	}
}

func (l *Library) Song(videoID string) (Song, bool) {
	i, ok := l.index[videoID]
	if !ok {
		return Song{}, false
	}
	return l.Songs[i], true
}

func (l *Library) Add(song Song) {
	songs := make([]Song, 0, len(l.Songs)+1)
	songs = append(songs, song)
	for _, s := range l.Songs {
		if s.Item.VideoID != song.Item.VideoID {
			songs = append(songs, s)
		}
	}
	l.Songs = songs
	l.reindex()
}

func (l *Library) Remove(videoID string) (string, bool) {
	song, ok := l.Song(videoID)
	if !ok {
		return "", false
	}
	l.Songs = slices.DeleteFunc(slices.Clone(l.Songs), func(s Song) bool { return s.Item.VideoID == videoID })
	l.reindex()
	return song.File, true
}

func (l *Library) Collection(id string) (Collection, bool) {
	for _, c := range l.Collections {
		if c.ID() == id {
			return c, true
		}
	}
	return Collection{}, false
}

func (l *Library) AddCollection(c Collection) {
	collections := make([]Collection, 0, len(l.Collections)+1)
	collections = append(collections, c)
	for _, other := range l.Collections {
		if other.ID() != c.ID() {
			collections = append(collections, other)
		}
	}
	l.Collections = collections
}

func (l *Library) SetCollectionTracks(id string, tracks []string) bool {
	for i := range l.Collections {
		if l.Collections[i].ID() == id {
			// A Writer may still be encoding the old slice.
			l.Collections = slices.Clone(l.Collections)
			l.Collections[i].Tracks = tracks
			return true
		}
	}
	return false
}

func (l *Library) RemoveCollection(id string) []string {
	removed, ok := l.Collection(id)
	if !ok {
		return nil
	}
	l.Collections = slices.DeleteFunc(slices.Clone(l.Collections), func(c Collection) bool { return c.ID() == id })
	wanted := l.CollectionTracks()
	drop := map[string]bool{}
	var files []string
	for _, videoID := range removed.Tracks {
		song, ok := l.Song(videoID)
		if !ok || song.Single || wanted[videoID] || drop[videoID] {
			continue
		}
		drop[videoID] = true
		files = append(files, song.File)
	}
	if len(drop) > 0 {
		l.Songs = slices.DeleteFunc(slices.Clone(l.Songs), func(s Song) bool { return drop[s.Item.VideoID] })
		l.reindex()
	}
	return files
}

// CollectionTracks is the video IDs that any collection lists.
func (l *Library) CollectionTracks() map[string]bool {
	ids := map[string]bool{}
	for _, c := range l.Collections {
		for _, videoID := range c.Tracks {
			ids[videoID] = true
		}
	}
	return ids
}

func (l *Library) Tracks(c Collection) []youtube.MusicItem {
	var items []youtube.MusicItem
	for _, videoID := range c.Tracks {
		if song, ok := l.Song(videoID); ok {
			items = append(items, song.Item)
		}
	}
	return items
}

func Download(ctx context.Context, dir, videoID, streamURL string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	temp, err := audio.Fetch(ctx, streamURL, dir)
	if err != nil {
		return "", err
	}
	defer fsutil.RemoveAll(filepath.Dir(temp))
	// The index lists the song as soon as this returns, so the audio must
	// survive a power cut by then.
	if err := syncFile(temp); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(videoID))
	name := hex.EncodeToString(sum[:]) + filepath.Ext(temp)
	if err := os.Rename(temp, filepath.Join(dir, name)); err != nil {
		return "", err
	}
	return name, nil
}

func syncFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0) // Windows syncs only files open for writing
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

type Writer struct{ fsutil.Writer }

func (w *Writer) Save(dir string, lib Library) {
	if dir != "" {
		w.Writer.Save(0, "saving downloads", func() error { return Write(dir, lib) })
	}
}
