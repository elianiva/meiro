// Package localplaylist keeps the playlists that live on this device and
// belong to no YouTube Music account.
package localplaylist

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/elianiva/meiro/internal/fsutil"
	"github.com/elianiva/meiro/youtube"
)

// idPrefix starts with VL, so an item of a playlist opens the playlist page,
// and goes on as no ID of YouTube does.
const idPrefix = "VLmeiro-"

// IsID reports whether id names a playlist on this device.
func IsID(id string) bool { return strings.HasPrefix(id, idPrefix) }

type Playlist struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Songs have a PlaylistSetID each, which tells the entries apart.
	Songs []youtube.MusicItem `json:"songs"`
}

// Item is the card of the playlist.
func (p Playlist) Item() youtube.MusicItem {
	songs := " songs"
	if len(p.Songs) == 1 {
		songs = " song"
	}
	item := youtube.MusicItem{ID: p.ID, BrowseID: p.ID, Title: p.Title, Subtitle: "This device • " + strconv.Itoa(len(p.Songs)) + songs, Kind: youtube.KindPlaylist}
	if i := slices.IndexFunc(p.Songs, func(song youtube.MusicItem) bool { return song.Thumbnail != "" }); i >= 0 {
		item.Thumbnail = p.Songs[i].Thumbnail
	}
	return item
}

// Library is the playlists, the newest first. Its methods replace the slices
// they change, as a Writer may still be encoding the old ones.
type Library struct {
	Playlists []Playlist `json:"playlists"`
}

func (l *Library) at(id string) int {
	return slices.IndexFunc(l.Playlists, func(p Playlist) bool { return p.ID == id })
}

func (l *Library) Playlist(id string) (Playlist, bool) {
	if i := l.at(id); i >= 0 {
		return l.Playlists[i], true
	}
	return Playlist{}, false
}

func (l *Library) Create(title string) Playlist {
	p := Playlist{ID: idPrefix + randomID(), Title: title}
	l.Playlists = append([]Playlist{p}, l.Playlists...)
	return p
}

func (l *Library) Delete(id string) {
	l.Playlists = slices.DeleteFunc(slices.Clone(l.Playlists), func(p Playlist) bool { return p.ID == id })
}

func (l *Library) Rename(id, title string) {
	l.edit(id, func(p *Playlist) { p.Title = title })
}

// Add puts song at the end of a playlist, unless the playlist has it already.
func (l *Library) Add(id string, song youtube.MusicItem) (added bool) {
	l.edit(id, func(p *Playlist) {
		if slices.ContainsFunc(p.Songs, func(other youtube.MusicItem) bool { return other.VideoID == song.VideoID }) {
			return
		}
		// What an account thinks of the song does not belong here.
		song.Like, song.Library, song.ProgressPercent = youtube.LikeUnknown, nil, 0
		song.PlaylistSetID = randomID()
		p.Songs, added = append(slices.Clone(p.Songs), song), true
	})
	return added
}

// Remove takes the entry with a PlaylistSetID out of a playlist.
func (l *Library) Remove(id, setID string) (removed bool) {
	l.edit(id, func(p *Playlist) {
		n := len(p.Songs)
		p.Songs = slices.DeleteFunc(slices.Clone(p.Songs), func(song youtube.MusicItem) bool { return song.PlaylistSetID == setID })
		removed = len(p.Songs) < n
	})
	return removed
}

func (l *Library) edit(id string, change func(p *Playlist)) {
	if i := l.at(id); i >= 0 {
		l.Playlists = slices.Clone(l.Playlists)
		change(&l.Playlists[i])
	}
}

func randomID() string {
	var id [8]byte
	_, _ = rand.Read(id[:]) // never fails
	return hex.EncodeToString(id[:])
}

// Read reads the playlists at path. It keeps a file it cannot read beside the
// new one, since the playlists have no other copy.
func Read(path string) Library {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Library{}
	}
	var l Library
	if err == nil {
		err = json.Unmarshal(data, &l)
	}
	if err != nil {
		log.Printf("reading the playlists on this device: %v", err)
		fsutil.SetAside(path, data)
		return Library{}
	}
	return l
}

type Writer struct{ fsutil.Writer }

func (w *Writer) Save(path string, l Library) {
	if path == "" {
		return
	}
	w.Writer.Save(0, "saving the playlists on this device", func() error {
		data, err := json.Marshal(l)
		if err != nil {
			return err
		}
		return fsutil.WriteFileAtomic(path, data, 0o600)
	})
}
