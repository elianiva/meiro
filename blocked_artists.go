package main

import (
	"cmp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

const blockedReason = "You blocked this song's artist."

// artistBlocks reports whether the song is by a blocked artist. Only the
// song's first credited artist counts: a blocked artist who only features on
// a song does not stop it from playing.
func (a *app) artistBlocks(item youtube.MusicItem) bool {
	if len(a.settings.BlockedArtists) == 0 || !isMusicTrack(item) {
		return false
	}
	id, _ := item.PrimaryArtist()
	return a.settings.ArtistBlocked(id)
}

func (a *app) artistIsBlocked(id string) bool { return a.settings.ArtistBlocked(id) }

// blockedArtistName is what the artist is called in messages and in the list
// of blocked artists.
func blockedArtistName(name string) string {
	if name = strings.TrimSpace(name); name != "" {
		return name
	}
	return "this artist"
}

func (a *app) blockArtist(id, name string) {
	if id == "" || a.artistIsBlocked(id) {
		return
	}
	name = strings.TrimSpace(name)
	a.settings.BlockedArtists = append(a.settings.BlockedArtists, settings.BlockedArtist{ID: id, Name: name})
	a.saveSettings()
	a.blockedArtistsChanged()
	a.say("Blocked " + blockedArtistName(name))
}

func (a *app) unblockArtist(id string) {
	index := slices.IndexFunc(a.settings.BlockedArtists, func(b settings.BlockedArtist) bool { return b.ID == id })
	if index < 0 {
		return
	}
	name := a.settings.BlockedArtists[index].Name
	a.settings.BlockedArtists = slices.Delete(a.settings.BlockedArtists, index, index+1)
	a.saveSettings()
	a.blockedArtistsChanged()
	a.say("Unblocked " + blockedArtistName(name))
}

// blockedArtistsChanged applies the list as it now is: songs by a blocked
// artist leave the queue and the lists, and the song playing is skipped if
// its artist was just blocked.
func (a *app) blockedArtistsChanged() {
	a.blockedVersion.Update(func(v uint64) uint64 { return v + 1 })
	a.applyAIFilterChange()
	if a.current.Peek().VideoID != "" && a.artistBlocks(a.current.Peek()) {
		a.skipExcluded(a.current.Peek())
	}
}

func (a *app) blockArtistButton(r *route, id string) {
	if r.target != youtube.TargetArtist || id == "" {
		return
	}
	type blockKey struct {
		blocked bool
		size    m3.ButtonSize
	}
	p := a.page.Peek()
	region(a, "the block button", func() blockKey {
		a.blockedVersion.Get()
		return blockKey{a.artistIsBlocked(id), a.heroButtonSize()}
	}, func(k blockKey) {
		label, icon, kind := "Block", m3.IconBlock, m3.Outlined
		if k.blocked {
			label, kind = "Unblock", m3.Tonal
		}
		m3.Button(m3.ButtonSpec{Label: label, Icon: icon, Kind: kind, Size: k.size, Key: "hero-block", OnClick: a.on(func() {
			if a.artistIsBlocked(id) {
				a.unblockArtist(id)
				return
			}
			a.blockArtist(id, p.detail.title)
		})})
	})
}

func (a *app) blockedArtistsCard() {
	sc := m3.Live()
	a.settingsCard("Blocked artists", m3.IconBlock, func() {
		settingLabel("Skip these artists",
			"Meiro skips their songs and hides them from lists and recommendations. Songs that only feature them still play. Block an artist from a song's menu or from their page.")
		region(a, "the blocked artists", a.blockedVersion.Get, func(uint64) {
			artists := slices.Clone(a.settings.BlockedArtists)
			if len(artists) == 0 {
				m3.Text(m3.BodyMedium, "No blocked artists.").Style(s.TextColor(sc.OnSurfaceVariant))
				return
			}
			ui.Column().Style(s.Gap(22)).Children(func() {
				for _, artist := range artists {
					ui.Row().Key("blocked-"+artist.ID).Style(s.Gap(12), s.Align(s.Center)).Children(func() {
						m3.Text(m3.BodyLarge, cmp.Or(artist.Name, artist.ID)).Style(s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.TextColor(sc.OnSurface))
						m3.Button(m3.ButtonSpec{Label: "Unblock", Kind: m3.Outlined, Size: m3.Small40, Key: "unblock-" + artist.ID, OnClick: a.on(func() { a.unblockArtist(artist.ID) })})
					})
				}
			})
		})
	})
}
