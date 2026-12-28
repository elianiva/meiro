package offline

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"pgregory.net/rapid"

	"github.com/elianiva/meiro/youtube"
)

func TestRemoveCollectionKeepsWantedSongs(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ids := rapid.SliceOfNDistinct(rapid.StringN(1, 3, 4), 1, 4, rapid.ID).Draw(t, "songs")
		single, keep := rapid.SliceOf(rapid.SampledFrom(ids)).Draw(t, "single"), rapid.SliceOf(rapid.SampledFrom(ids)).Draw(t, "keep")
		var lib Library
		for _, id := range slices.Backward(ids) {
			lib.Add(Song{Item: youtube.MusicItem{VideoID: id, Title: id}, File: id, Single: slices.Contains(single, id)})
		}
		repeats := rapid.SliceOf(rapid.SampledFrom(ids)).Draw(t, "repeats")
		lib.Collections = []Collection{{Item: youtube.MusicItem{BrowseID: "VLPLkeep"}, Tracks: keep}, {Item: youtube.MusicItem{BrowseID: "VLPLdrop"}, Tracks: slices.Concat(ids, repeats)}}
		saving := lib // a Writer may still be encoding it
		stays := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !slices.Contains(keep, id) && !slices.Contains(single, id) })
		removed := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return slices.Contains(stays, id) })
		if files := lib.RemoveCollection("VLPLdrop"); !slices.Equal(files, removed) || !slices.EqualFunc(lib.Songs, stays, func(s Song, id string) bool { return s.Item.VideoID == id }) || len(lib.Collections) != 1 {
			t.Fatalf("files = %q, want %q; songs = %+v, want %q", files, removed, lib.Songs, stays)
		}
		for _, id := range ids {
			if song, ok := lib.Song(id); ok != slices.Contains(stays, id) || ok && song.File != id {
				t.Fatalf("Song(%q) = %+v, %v with %q left", id, song, ok, stays)
			}
		}
		if !slices.EqualFunc(saving.Songs, ids, func(s Song, id string) bool { return s.Item.VideoID == id }) {
			t.Fatalf("the save in progress now holds %+v, want %q", saving.Songs, ids)
		}
	})
}

func TestReadKeepsListedSongsAndSweepsUnlistedAudio(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		dir, keys := t.TempDir(), rapid.SliceOfNDistinct(rapid.StringMatching(`[0-9a-f]{64}`), 2, 2, rapid.ID).Draw(rt, "keys")
		vid, listed, unlisted := rapid.StringN(1, 4, 8).Draw(rt, "vid"), keys[0]+".webm", keys[1]+".m4a"
		for _, name := range []string{listed, unlisted, "notes.txt"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
				rt.Fatal(err)
			}
		}
		if err := Write(dir, Library{Songs: []Song{{Item: youtube.MusicItem{VideoID: vid, Title: vid}, File: listed}}}); err != nil {
			rt.Fatal(err)
		}
		s, ok := func() (Song, bool) { read := Read(dir); return read.Song(vid) }()
		has := func(n string) bool { _, err := os.Stat(filepath.Join(dir, n)); return err == nil }
		if !ok || s.File != listed || s.Item.Title != vid || !has(listed) || has(unlisted) || !has("notes.txt") {
			rt.Fatalf("song = %+v, %v; listed %v, unlisted %v, notes %v", s, ok, has(listed), has(unlisted), has("notes.txt"))
		}
	})
}

func TestADamagedIndexNeverCostsTheAudio(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		dir, err := os.MkdirTemp(t.TempDir(), "")
		if err != nil {
			rt.Fatal(err)
		}
		keys := rapid.SliceOfNDistinct(rapid.StringMatching(`[0-9a-f]{64}`), 2, 5, rapid.ID).Draw(rt, "keys")
		var lib Library
		for _, key := range keys[1:] {
			lib.Add(Song{Item: youtube.MusicItem{VideoID: key[:11], Title: key}, File: key + ".webm"})
		}
		if err := Write(dir, lib); err != nil {
			rt.Fatal(err)
		}
		index := filepath.Join(dir, indexName)
		damaged, err := os.ReadFile(index)
		if err != nil {
			rt.Fatal(err)
		}
		cut := rapid.IntRange(0, len(damaged)-1).Draw(rt, "cut")
		unreadable := rapid.Bool().Draw(rt, "unreadable")
		if damaged = damaged[:cut]; rapid.Bool().Draw(rt, "zeros") {
			damaged = make([]byte, cut)
		}
		if err := os.WriteFile(index, damaged, 0o600); err != nil {
			rt.Fatal(err)
		}
		if unreadable { // a folder in its place fails to read for every user
			if err := errors.Join(os.Remove(index), os.Mkdir(index, 0o700)); err != nil {
				rt.Fatal(err)
			}
		}
		for _, key := range keys {
			if err := os.WriteFile(filepath.Join(dir, key+".webm"), []byte("x"), 0o600); err != nil {
				rt.Fatal(err)
			}
		}
		for range rapid.IntRange(2, 4).Draw(rt, "launches") {
			read := Read(dir)
			if rapid.Bool().Draw(rt, "save") {
				read.Add(Song{Item: youtube.MusicItem{VideoID: "new"}, File: keys[0] + ".webm"})
				if err := Write(dir, read); err != nil {
					rt.Fatal(err)
				}
			}
		}
		for _, key := range keys {
			if _, err := os.Stat(filepath.Join(dir, key+".webm")); err != nil {
				rt.Fatalf("the audio is gone: %v", err)
			}
		}
		aside, err := filepath.Glob(index + ".damaged-*")
		if err != nil || len(aside) != 1 {
			rt.Fatalf("indexes set aside: %q, %v; want one", aside, err)
		}
		if kept, err := os.ReadFile(aside[0]); !unreadable && (err != nil || !bytes.Equal(kept, damaged)) {
			rt.Fatalf("set aside %q, %v; want %q", kept, err, damaged)
		}
	})
}

func TestChangingTracksLeavesASaveInProgressAlone(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		tracks := rapid.SliceOfN(rapid.StringN(1, 4, 8), 1, 4).Draw(t, "tracks")
		lib := Library{Collections: []Collection{{Item: youtube.MusicItem{BrowseID: "VLPLa"}, Tracks: slices.Clone(tracks)}}}
		saving := lib
		if !lib.SetCollectionTracks("VLPLa", append(slices.Clone(tracks), "added")) {
			t.Fatal("the collection was not found")
		}
		if !slices.Equal(saving.Collections[0].Tracks, tracks) || len(lib.Collections[0].Tracks) != len(tracks)+1 {
			t.Fatalf("saving %q, library %q", saving.Collections[0].Tracks, lib.Collections[0].Tracks)
		}
	})
}
