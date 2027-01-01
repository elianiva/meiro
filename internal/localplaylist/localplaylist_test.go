package localplaylist

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/youtube"
)

func shape(l Library) []string {
	var out []string
	for _, p := range l.Playlists {
		line := p.ID + " " + p.Title
		for _, song := range p.Songs {
			line += " " + song.VideoID + "/" + song.PlaylistSetID
		}
		out = append(out, line)
	}
	return out
}

// Edits follow plain lists, survive a save, and leave alone the copy that a
// save in progress still encodes.
func TestPlaylistsFollowASimpleModel(t *testing.T) {
	type list struct {
		id, title string
		songs     []string
	}
	tear.Check(t, func(rt *tear.T) {
		dir, err := os.MkdirTemp(t.TempDir(), "")
		if err != nil {
			rt.Fatal(err)
		}
		path := filepath.Join(dir, "playlists.json")
		var l Library
		var model []list
		title := tear.StringN(1, 6, 20)
		for range tear.IntRange(1, 25).Draw(rt, "steps") {
			before := l
			was := shape(before)
			at := -1
			if len(model) > 0 {
				at = tear.IntRange(0, len(model)-1).Draw(rt, "playlist")
			}
			switch step := tear.SampledFrom([]string{"create", "add", "add", "remove", "rename", "delete", "restart"}).Draw(rt, "step"); {
			case step == "create" || at < 0:
				name := title.Draw(rt, "title")
				model = slices.Insert(model, 0, list{id: l.Create(name).ID, title: name})
			case step == "add":
				id := tear.SampledFrom([]string{"a", "b", "c"}).Draw(rt, "song")
				fresh := !slices.Contains(model[at].songs, id)
				if added := l.Add(model[at].id, youtube.MusicItem{VideoID: id, PlaylistSetID: "from-youtube", Like: youtube.Liked}); added != fresh {
					rt.Fatalf("Add(%q) = %v with %q in the playlist", id, added, model[at].songs)
				}
				if fresh {
					model[at].songs = append(slices.Clone(model[at].songs), id)
				}
			case step == "remove" && len(model[at].songs) > 0:
				i := tear.IntRange(0, len(model[at].songs)-1).Draw(rt, "entry")
				p, _ := l.Playlist(model[at].id)
				if !l.Remove(p.ID, p.Songs[i].PlaylistSetID) || l.Remove(p.ID, p.Songs[i].PlaylistSetID) {
					rt.Fatal("an entry does not go exactly once")
				}
				model[at].songs = slices.Delete(slices.Clone(model[at].songs), i, i+1)
			case step == "rename":
				model[at].title = title.Draw(rt, "title")
				l.Rename(model[at].id, model[at].title)
			case step == "delete":
				l.Delete(model[at].id)
				model = slices.Delete(slices.Clone(model), at, at+1)
			case step == "restart":
				var w Writer
				w.Save(path, l)
				w.Wait()
				l = Read(path)
			}
			if !slices.Equal(shape(before), was) {
				rt.Fatalf("the copy being saved changed to %q, was %q", shape(before), was)
			}
			if len(l.Playlists) != len(model) {
				rt.Fatalf("%q, want %+v", shape(l), model)
			}
			for i, want := range model {
				got := l.Playlists[i]
				ids := []string{}
				for _, song := range got.Songs {
					ids = append(ids, song.VideoID)
					if song.Like != youtube.LikeUnknown {
						rt.Fatalf("%q keeps an account's rating", song.VideoID)
					}
				}
				item := got.Item()
				if got.ID != want.id || got.Title != want.title || !slices.Equal(ids, append([]string{}, want.songs...)) || !IsID(got.ID) ||
					item.Target() != (youtube.Target{Kind: youtube.TargetPlaylist, ID: want.id}) {
					rt.Fatalf("%q, want %+v", shape(l), model)
				}
			}
		}
	})
}

func TestADamagedFileIsKept(t *testing.T) {
	tear.Check(t, func(rt *tear.T) {
		dir, err := os.MkdirTemp(t.TempDir(), "")
		if err != nil {
			rt.Fatal(err)
		}
		path := filepath.Join(dir, "playlists.json")
		damaged := fmt.Sprintf(`{"playlists":[{"title":%q`, tear.String().Draw(rt, "title"))
		if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
			rt.Fatal(err)
		}
		l := Read(path)
		l.Create("New")
		var w Writer
		w.Save(path, l)
		w.Wait()
		kept, _ := filepath.Glob(path + ".damaged-*")
		if len(kept) != 1 {
			rt.Fatalf("kept %q", kept)
		}
		if data, _ := os.ReadFile(kept[0]); string(data) != damaged || len(Read(path).Playlists) != 1 {
			rt.Fatalf("kept %q, want %q", data, damaged)
		}
	})
}
