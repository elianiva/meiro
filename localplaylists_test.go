package main

import (
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/localplaylist"
	"github.com/elianiva/meiro/youtube"
)

// localMusic serves the songs to add, and keeps what YouTube was told about
// playlists that are none of its business.
type localMusic struct {
	integrationsPlaylistMusic
	leaks []string
}

func (m *localMusic) RoundTrip(request *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(request.Body)
	request.Body = io.NopCloser(strings.NewReader(string(body)))
	if strings.Contains(string(body), "meiro-") || strings.Contains(request.URL.Path, "playlist") {
		m.leaks = append(m.leaks, request.URL.Path+" "+string(body))
	}
	return m.integrationsPlaylistMusic.RoundTrip(request)
}

// localApp starts Meiro with the playlists saved at path.
func localApp(r *rootUITrialTB, m *localMusic, path string, signedIn bool) *app {
	a, _ := playbackApp(r)
	a.settings.AutoPlay = true
	a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
		return youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: m}, CookieAuth: auth})
	}
	a.account.public = a.account.newClient(nil)
	if signedIn {
		signIn(r, a)
	}
	a.openLocalPlaylists(path)
	r.Cleanup(a.local.writer.Wait)
	return a
}

// A user makes, fills, plays, renames and deletes playlists on this device,
// with an account or without one, and YouTube hears nothing of it.
func TestPlaylistsOnThisDevice(tb *testing.T) {
	type list struct {
		title string
		songs []string
	}
	names := []string{"Rainy", "Gym", "Focus", "Drive", "Sleep", "Party", "Dinner", "Work", "Sunday", "Metal", "Jazz", "Chill"}
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		resetFakes()
		signedIn := tear.Bool().Draw(t, "signed in")
		m := &localMusic{integrationsPlaylistMusic: integrationsPlaylistMusic{tracks: rapidTracks("one", 4), pageSize: 9}}
		path := filepath.Join(r.TempDir(), "playlists.json")
		var a *app
		var tt *ui.Tester
		start := func() {
			a = localApp(r, m, path, signedIn)
			a.router.Push("/library")
			tt = newTester(r, a.view, 1000, 1000)
			tt.Frame()
		}
		start()
		var model []list
		free := slices.Clone(names)
		name := func() string {
			title := free[0]
			free = free[1:]
			return title
		}
		click := func(label string) { t.Helper(); click(r, tt, label); tt.Frame() }
		visit := func(path string) {
			tt.Advance(20 * time.Second) // the toasts of the step before go
			a.router.Push(path)
			tt.Frame()
		}
		menu := func(title, entry string) {
			t.Helper()
			r.must(tt.RightClick(title) == nil, "no %q to click: %q", title, tt.Texts())
			tt.Frame()
			click(entry)
		}
		id := func(title string) string {
			i := slices.IndexFunc(a.local.lib.Playlists, func(p localplaylist.Playlist) bool { return p.Title == title })
			r.must(i >= 0, "%q is not saved", title)
			return a.local.lib.Playlists[i].ID
		}
		create := func(title string) {
			if signedIn {
				click("This device")
			}
			a.newPlaylist.Peek().name.Set(title)
			tt.Frame()
			click("Create")
		}
		for range tear.IntRange(2, 8).Draw(t, "steps") {
			at := -1
			if len(model) > 0 {
				at = tear.IntRange(0, len(model)-1).Draw(t, "playlist")
			}
			song := tear.SampledFrom(m.tracks).Draw(t, "song")
			step := tear.SampledFrom([]string{"create", "create with", "add", "add", "remove", "rename", "delete", "play", "restart"}).Draw(t, "step")
			if at < 0 && step != "create with" {
				step = "create"
			}
			if len(free) == 0 {
				step = "restart"
			}
			switch step {
			case "create":
				visit("/library")
				title := name()
				click("New playlist")
				create(title)
				model = slices.Insert(model, 0, list{title: title})
			case "create with":
				visit("/playlist/VLPL_rapid")
				title := name()
				menu(song.Title, "Add to playlist")
				click("New playlist")
				create(title)
				model = slices.Insert(model, 0, list{title, []string{song.VideoID}})
			case "add":
				visit("/playlist/VLPL_rapid")
				menu(song.Title, "Add to playlist")
				click("Add to " + model[at].title)
				if !slices.Contains(model[at].songs, song.VideoID) {
					model[at].songs = append(model[at].songs, song.VideoID)
				}
			case "remove":
				if !slices.Contains(model[at].songs, song.VideoID) {
					continue
				}
				visit("/playlist/" + id(model[at].title))
				menu(song.Title, "Remove from playlist")
				model[at].songs = slices.DeleteFunc(model[at].songs, func(id string) bool { return id == song.VideoID })
			case "rename":
				visit("/playlist/" + id(model[at].title))
				click("More options for " + model[at].title)
				click("Rename playlist")
				model[at].title = name()
				a.newPlaylist.Peek().name.Set(model[at].title)
				tt.Frame()
				click("Rename")
			case "delete":
				gone := id(model[at].title)
				visit("/playlist/" + gone)
				click("More options for " + model[at].title)
				click("Delete playlist")
				click("Delete")
				r.must(a.router.Path() == "/library", "the page of a deleted playlist stays: %s", a.router.Path())
				model = slices.Delete(model, at, at+1)
				visit("/playlist/" + gone)
				r.must(tt.HasText("no longer on this device"), "a deleted playlist shows %q", tt.Texts())
			case "play":
				if len(model[at].songs) == 0 {
					continue
				}
				visit("/playlist/" + id(model[at].title))
				click("Play")
				r.must(a.current.Peek().VideoID == model[at].songs[0], "plays %q, want %q", a.current.Peek().VideoID, model[at].songs[0])
			case "restart":
				a.local.writer.Wait()
				a.player.Stop()
				start()
			}

			// Going back to a page kept from before the step shows the edit too.
			for _, want := range model {
				visit("/playlist/" + id(want.title))
				var got []string
				for _, item := range a.page.Peek().playable {
					got = append(got, item.VideoID)
				}
				r.must(slices.Equal(got, want.songs) && tt.HasText(want.title), "after %s, %q shows %q, want %q", step, want.title, got, want.songs)
			}
			visit("/library")
			want := []string{newPlaylistItem.Title}
			for _, list := range model {
				want = append(want, list.title)
			}
			var got []string
			for _, row := range a.page.Peek().rows {
				for _, item := range row.items {
					got = append(got, item.Title)
				}
			}
			r.must(len(got) >= len(want) && slices.Equal(got[:len(want)], want) && tt.HasText("Liked Music") == signedIn && tt.HasText("Your library lives here") == !signedIn,
				"after %s, the library shows %q, want %q first: %q", step, got, want, tt.Texts())
			r.must(len(m.leaks) == 0, "after %s, YouTube heard %q", step, m.leaks)
		}
	})
}

// The playlists on this device show and take songs while YouTube does not
// answer.
func TestPlaylistsOnThisDeviceWorkOffline(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		music := &switchable{}
		music.set(tear.SampledFrom([]string{"offline", "server"}).Draw(t, "failure"))
		a := newTestApp(r)
		a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
			return youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: music}, CookieAuth: auth})
		}
		a.account.public = a.account.newClient(nil)
		signIn(r, a)
		list := a.local.lib.Create("Rainy")
		a.local.lib.Add(list.ID, youtube.MusicItem{VideoID: "one", Title: "First song"})
		a.saveLocalPlaylists()
		tt := open(r, a, "/library")
		r.must(tt.HasText("Rainy") && tt.HasText("New playlist") && tt.HasText("Retry"), "the library shows %q", tt.Texts())
		a.openAddToPlaylist(youtube.MusicItem{VideoID: "two", Title: "Second song"})
		tt.Frame()
		click(r, tt, "Add to Rainy")
		a.router.Push("/playlist/" + list.ID)
		tt.Frame()
		r.must(tt.HasText("First song") && tt.HasText("Second song"), "the playlist shows %q", tt.Texts())
	})
}

// A download of a playlist on this device follows its name and its new songs,
// and goes with it, save for the songs that something else keeps.
func TestDownloadsFollowAPlaylistOnThisDevice(tb *testing.T) {
	mediaURL := downloadTone(tb)
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		a := likeApp(r, false)
		a.openDownloads(filepath.Join(r.TempDir(), "Downloads"))
		r.Cleanup(a.downloads.writer.Wait)
		resolve := &resolved{err: map[string]error{}, url: func(string, int) (string, error) { return mediaURL, nil }}
		a.streams = audio.NewURLs(resolve.resolve)
		songs := rapidTracks("one", tear.IntRange(2, 4).Draw(t, "songs"))
		single := tear.SampledFrom(songs).Draw(t, "also downloaded alone")
		list := a.local.lib.Create("Rainy")
		for _, song := range songs[:len(songs)-1] {
			a.local.lib.Add(list.ID, song)
		}
		a.saveLocalPlaylists()
		a.downloadSong(single)
		tt := open(r, a, "/playlist/"+list.ID)
		click(r, tt, "Download")
		a.openAddToPlaylist(songs[len(songs)-1])
		tt.Frame()
		click(r, tt, "Add to Rainy")
		a.openRenamePlaylist(list.ID, "Rainy")
		a.newPlaylist.Peek().name.Set("Stormy")
		a.createNewPlaylist()
		tt.Frame()
		saved, _ := a.downloads.lib.Collection(list.ID)
		r.must(len(a.downloads.lib.Songs) == len(songs) && len(saved.Tracks) == len(songs) && saved.Item.Title == "Stormy", "%d songs saved, the download is %+v", len(a.downloads.lib.Songs), saved)
		a.askDeletePlaylist(list.ID, "Stormy")
		tt.Frame()
		r.must(tt.HasText("with its downloads"), "the question leaves out the downloads: %q", tt.Texts())
		click(r, tt, "Delete")
		r.must(len(a.downloads.lib.Collections) == 0 && len(a.downloads.lib.Songs) == 1 && a.isDownloaded(single.VideoID), "left %+v", a.downloads.lib)
	})
}
