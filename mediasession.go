package main

import (
	"log"
	"time"

	"github.com/elianiva/meiro/internal/discordrpc"
	"github.com/elianiva/meiro/systemmedia"
	"github.com/elianiva/meiro/youtube"
)

const discordPresenceApplicationID = "1561435721456296087"

func (a *app) systemMediaControls() systemmedia.Controls {
	on := func(fn func()) func() { return func() { a.update(fn) } }
	return systemmedia.Controls{
		Play:     on(a.resume),
		Pause:    on(a.pause),
		Toggle:   on(a.togglePlay),
		Stop:     on(a.stopAtQueueEnd),
		Next:     on(a.advance),
		Previous: on(a.previous),
		Seek: func(position time.Duration) {
			a.update(func() { a.seek(position) })
		},
		SetVolume: func(volume float64) {
			a.update(func() {
				a.setVolume(volume * 100)
				a.saveSettings()
			})
		},
		SetShuffle: func(shuffle bool) {
			a.update(func() { a.setShuffle(shuffle) })
		},
		SetLoop: func(loop systemmedia.Loop) {
			a.update(func() {
				a.repeat.Set(repeatFromLoop(loop))
				a.syncSystemMedia()
			})
		},
	}
}

var repeatLoops = [...]systemmedia.Loop{
	repeatOff:   systemmedia.LoopNone,
	repeatQueue: systemmedia.LoopPlaylist,
	repeatTrack: systemmedia.LoopTrack,
}

func repeatFromLoop(loop systemmedia.Loop) repeatMode {
	for mode, l := range repeatLoops {
		if l == loop {
			return repeatMode(mode)
		}
	}
	return repeatOff
}

func (a *app) syncSystemMedia() {
	a.syncDesktop()
	a.syncDiscordPresence()
	if a.media == nil {
		return
	}
	status := systemmedia.Stopped
	switch {
	case a.player.Playing():
		status = systemmedia.Playing
	case a.player.Paused():
		status = systemmedia.Paused
	}
	position := time.Duration(0)
	if a.player.Active() {
		position = a.player.Position()
	}
	hasTrack := a.current.Peek().VideoID != ""
	canNext := false
	if hasTrack {
		_, canNext = a.queue.nextEligible(a.settings.AutoPlay, a.repeat.Peek(), a.settings.AutoSkipDisliked)
		if !canNext && a.settings.AutoPlay {
			// With nothing after the song playing, Next asks for recommendations.
			canNext = a.player.Playing() && a.queue.remaining() == 0 || a.upNext.load.busy() || !a.upNext.fetched || a.upNext.token != ""
		}
	}
	if err := a.media.Update(systemmedia.State{
		VideoID:     a.current.Peek().VideoID,
		Title:       a.current.Peek().Title,
		Artist:      shownArtist(a.current.Peek()),
		Album:       a.current.Peek().Album,
		ArtworkURL:  a.current.Peek().Thumbnail,
		Duration:    a.total.Peek(),
		Position:    position,
		SeekVersion: a.seekVersion,
		Status:      status,
		Loop:        repeatLoops[a.repeat.Peek()],
		Volume:      a.volume / 100,
		CanPlay:     hasTrack,
		CanPause:    a.player.Playing(),
		CanNext:     canNext,
		CanPrevious: hasTrack,
		CanSeek:     a.total.Peek() > 0 && a.player.Active(),
		Shuffle:     a.shuffle.Peek(),
	}); err != nil {
		log.Printf("system media controls unavailable: %v", err)
		if closeErr := a.media.Close(); closeErr != nil {
			log.Printf("close system media controls: %v", closeErr)
		}
		a.media = nil
	}
}

func (a *app) syncDiscordPresence() {
	if !a.settings.DiscordPresence {
		a.closeDiscordPresence()
		return
	}
	if a.desktop == nil {
		return
	}
	if !a.player.Playing() || a.current.Peek().VideoID == "" {
		if a.discord != nil {
			a.discord.Update(discordrpc.State{})
		}
		return
	}
	if a.discord == nil {
		a.discord = discordrpc.New(discordPresenceApplicationID)
	}
	a.discord.Update(discordPresenceState(a.current.Peek(), a.player.Position(), a.total.Peek(), a.seekVersion))
}

// shownSubtitle is the plain line under a track's title. A track from an
// album page has no subtitle of its own, so it shows its credits instead.
func shownSubtitle(item youtube.MusicItem) string {
	if item.Subtitle != "" {
		return item.Subtitle
	}
	line := ""
	for _, part := range item.PlayerByline() {
		line += part.Text
	}
	return line
}

func shownArtist(item youtube.MusicItem) string {
	if item.Artists != "" {
		return item.Artists
	}
	if item.Artist != "" {
		return item.Artist
	}
	if item.Kind == youtube.KindEpisode {
		return ""
	}
	return item.Subtitle
}

func discordPresenceState(item youtube.MusicItem, position, total time.Duration, seekVersion uint64) discordrpc.State {
	return discordrpc.State{
		VideoID:     item.VideoID,
		Title:       item.Title,
		Artist:      shownArtist(item),
		ArtworkURL:  item.Thumbnail,
		Position:    position,
		Duration:    total,
		SeekVersion: seekVersion,
		Playing:     true,
	}
}

func (a *app) closeDiscordPresence() {
	if a.discord == nil {
		return
	}
	session := a.discord
	a.discord = nil
	a.run(session.Close)
}
