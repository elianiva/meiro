package main

import (
	"context"
	"log"
	"math"
	"time"

	"github.com/elianiva/meiro/youtube"
)

const loudnessTimeout = 15 * time.Second

func (a *app) applyLoudness() {
	value, ok := a.knownLoudness(a.current.Peek().VideoID)
	a.loudness = value.LoudnessDB
	a.loudnessOK.Set(ok)
	a.pushVolume()
}

// pushVolume gives the player the volume, with the gain of the track playing.
func (a *app) pushVolume() {
	a.player.SetVolume(playbackVolume(a.volume, a.loudness, a.loudnessOK.Peek() && a.settings.NormalizeLoudness, a.settings.LogVolume))
}

const loudnessWait = 2 * time.Second

func (a *app) loudnessClient(videoID string) *youtube.Client {
	if a.account.session.Peek() == nil || !a.settings.NormalizeLoudness {
		return nil
	}
	if _, ok := a.knownLoudness(videoID); ok {
		return nil
	}
	return a.account.session.Peek().client
}

// loudnessLookup is one request for a track's loudness, shared by everything
// that needs the track while the request is out. value and err are set before
// done closes.
type loudnessLookup struct {
	done  chan struct{}
	value youtube.Loudness
	err   error
}

// wait reports whether the lookup finished before ctx did.
func (l *loudnessLookup) wait(ctx context.Context) bool {
	select {
	case <-l.done:
	case <-ctx.Done():
	}
	select {
	case <-l.done:
		return true
	default:
		return false
	}
}

// knownLoudness is the loudness of a track, if a lookup has found it. It first
// moves what finished lookups found into loudnessMap.
func (a *app) knownLoudness(videoID string) (youtube.Loudness, bool) {
	for id, lookup := range a.loudnessLookups {
		select {
		case <-lookup.done:
			delete(a.loudnessLookups, id)
			if lookup.err == nil {
				a.loudnessMap.Put(id, lookup.value)
			}
		default:
		}
	}
	return a.loudnessMap.Get(videoID)
}

// lookUpLoudness joins the lookup that is out for the track, or makes one. It
// returns nil when the loudness is known or not wanted. The caller must run
// request, if there is one, off the main thread. No caller's task cancels it,
// since others may wait for the same lookup.
func (a *app) lookUpLoudness(videoID string) (lookup *loudnessLookup, request func()) {
	client := a.loudnessClient(videoID)
	if client == nil {
		return nil, nil
	}
	if lookup = a.loudnessLookups[videoID]; lookup != nil {
		return lookup, nil
	}
	lookup = &loudnessLookup{done: make(chan struct{})}
	a.loudnessLookups[videoID] = lookup
	return lookup, func() {
		defer close(lookup.done)
		ctx, cancel := context.WithTimeout(context.Background(), loudnessTimeout)
		defer cancel()
		lookup.value, lookup.err = client.Loudness(ctx, videoID)
		if lookup.err != nil {
			log.Printf("playback: loudness unavailable video_id=%s: %v", videoID, lookup.err)
		}
	}
}

// fetchLoudness gets the loudness of a track that may play later. A reply that
// comes after the track has started does not change its volume.
func (a *app) fetchLoudness(item youtube.MusicItem) {
	if _, request := a.lookUpLoudness(item.VideoID); request != nil {
		a.run(request)
	}
}

// fetchCurrentLoudness gets the loudness of the track that plays and applies
// it as soon as it is there.
func (a *app) fetchCurrentLoudness() {
	item := a.current.Peek()
	lookup, request := a.lookUpLoudness(item.VideoID)
	if lookup == nil {
		return
	}
	startTask(a, &a.loudnessLoad, loudnessTimeout, func(ctx context.Context) (bool, error) {
		if request != nil {
			request()
		}
		return lookup.wait(ctx), nil
	}, func(finished bool, _ error) {
		if finished && a.current.Peek().VideoID == item.VideoID {
			a.applyLoudness()
			a.syncSystemMedia()
		}
	})
}

const (
	decibelsPerDecade = 20
	logVolumeDecades  = 3
)

func playbackVolume(volume, loudness float64, normalize, logarithmic bool) float64 {
	volume /= 100
	if logarithmic {
		volume = (math.Pow(10, logVolumeDecades*volume) - 1) / (math.Pow(10, logVolumeDecades) - 1)
	}
	gain := 1.0
	if normalize {
		gain = math.Pow(10, -loudness/decibelsPerDecade)
	}
	return min(max(volume*gain, 0), 1)
}

func (a *app) setNormalizeLoudness(enabled bool) {
	if a.settings.NormalizeLoudness == enabled {
		return
	}
	a.settings.NormalizeLoudness = enabled
	a.saveSettings()
	a.applyLoudness()
	if enabled && a.current.Peek().VideoID != "" {
		a.fetchCurrentLoudness()
	}
}
