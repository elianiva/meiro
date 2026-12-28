package main

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/elianiva/meiro/internal/lru"
	"github.com/elianiva/meiro/youtube"
)

const (
	aiFilterCacheLimit = 512
	aiLookupTimeout    = 10 * time.Second
	maxAIRefills       = 3
)

type aiFilterState struct {
	mu      sync.Mutex
	cache   *lru.Cache[string, youtube.AIDisclosure]
	version uint64
}

func newAIFilter() aiFilterState {
	return aiFilterState{cache: lru.New[string, youtube.AIDisclosure](aiFilterCacheLimit)}
}

func (s *aiFilterState) get(videoID string) (youtube.AIDisclosure, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cache.Get(videoID)
}

func (s *aiFilterState) put(videoID string, status youtube.AIDisclosure) bool {
	if videoID == "" || status == youtube.AIUnknown {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.cache.Peek(videoID); ok && old == status {
		return false
	}
	s.cache.Put(videoID, status)
	s.version++
	return true
}

func (s *aiFilterState) generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

func isMusicTrack(item youtube.MusicItem) bool {
	return item.Target().Kind == youtube.TargetTrack && !item.IsEpisode()
}

func (a *app) aiDisclosure(item youtube.MusicItem) youtube.AIDisclosure {
	if item.AIDisclosure != youtube.AIUnknown {
		return item.AIDisclosure
	}
	status, _ := a.aiFilter.get(item.VideoID)
	return status
}

func (a *app) aiExcludes(item youtube.MusicItem) bool {
	return a.settings.ExcludeAIGenerated && isMusicTrack(item) &&
		a.aiDisclosure(item) == youtube.AIAlteredOrGenerated
}

// excludesItem reports whether playback skips the item: a song YouTube marks
// as made with AI, or a song by a blocked artist.
func (a *app) excludesItem(item youtube.MusicItem) bool {
	return a.aiExcludes(item) || a.artistBlocks(item)
}

// filtering reports whether any setting can exclude a song.
func (a *app) filtering() bool {
	return a.settings.ExcludeAIGenerated || len(a.settings.BlockedArtists) > 0
}

func (a *app) visibleItems(items []youtube.MusicItem) []youtube.MusicItem {
	if !a.filtering() {
		return items
	}
	kept := make([]youtube.MusicItem, 0, len(items))
	for _, item := range items {
		if !a.excludesItem(item) {
			kept = append(kept, item)
		}
	}
	return kept
}

func (a *app) rememberAIDisclosure(videoID string, status youtube.AIDisclosure) {
	if a.aiFilter.put(videoID, status) {
		a.page.Peek().changed()
	}
	if status == youtube.AIUnknown {
		return
	}
	a.queue.each(func(item *youtube.MusicItem) {
		if item.VideoID == videoID {
			item.AIDisclosure = status
		}
	})
	if a.current.Peek().VideoID == videoID {
		a.editCurrent(func(c *youtube.MusicItem) { c.AIDisclosure = status })
	}
}

func (a *app) setExcludeAIGenerated(enabled bool) {
	if a.settings.ExcludeAIGenerated == enabled {
		return
	}
	a.settings.ExcludeAIGenerated = enabled
	a.saveSettings()
	a.applyAIFilterChange()
}

func (a *app) applyAIFilterChange() {
	if a.filtering() {
		a.queue.dropMarkedAI(a.excludesItem)
	} else if a.playErr.Peek() == aiExcludedReason || a.playErr.Peek() == blockedReason {
		a.playErr.Set("")
		a.rawPlayErr = ""
	}
	a.page.Peek().changed()
	a.queueChanged()
	a.refresh()
}

func (a *app) checkAIBeforePlay(item youtube.MusicItem, startAt time.Duration, changed bool) bool {
	if a.excludesItem(item) {
		a.skipExcluded(item)
		return true
	}
	if !a.settings.ExcludeAIGenerated || !isMusicTrack(item) || a.aiDisclosure(item) != youtube.AIUnknown {
		return false
	}
	client := a.client()
	videoID := item.VideoID
	ahead := a.aiAheadOf
	if !a.aiAhead.busy() || ahead.videoID != videoID {
		a.aiAhead.stop()
		a.aiAheadOf, ahead = nil, nil
	}
	startTask(a, &a.aiCheck, aiLookupTimeout, func(ctx context.Context) (youtube.AIDisclosure, error) {
		if err := ctx.Err(); err != nil {
			return youtube.AIUnknown, err
		}
		a.player.Stop()
		if ahead == nil {
			return client.AIDisclosure(ctx, videoID)
		}
		select {
		case <-ahead.done:
			return ahead.status, ahead.err
		case <-ctx.Done():
			return youtube.AIUnknown, ctx.Err()
		}
	}, func(status youtube.AIDisclosure, err error) {
		if err != nil {
			log.Printf("playback: AI disclosure unavailable video_id=%s: %v", videoID, err)
			status = youtube.AIUnknown
		}
		a.rememberAIDisclosure(videoID, status)
		if a.settings.ExcludeAIGenerated && status == youtube.AIAlteredOrGenerated {
			a.skipExcluded(item)
			return
		}
		a.startTrackNow(item, startAt, changed)
	})
	return true
}

// aiLookup is a request for the AI status of the song that plays next. status
// and err are set before done closes.
type aiLookup struct {
	videoID string
	done    chan struct{}
	status  youtube.AIDisclosure
	err     error
}

// askAIAhead asks for the AI status of the song that plays next, so that it
// can start without a wait. It asks once: after a failure, checkAIBeforePlay
// asks again when the song starts.
func (a *app) askAIAhead(next youtube.MusicItem) {
	if a.starting() || !a.player.Active() || next.VideoID == a.current.Peek().VideoID ||
		a.aiAheadOf != nil && a.aiAheadOf.videoID == next.VideoID {
		return
	}
	client := a.client()
	lookup := &aiLookup{videoID: next.VideoID, done: make(chan struct{})}
	a.aiAheadOf = lookup
	startTask(a, &a.aiAhead, aiLookupTimeout, func(ctx context.Context) (youtube.AIDisclosure, error) {
		defer close(lookup.done)
		lookup.status, lookup.err = client.AIDisclosure(ctx, lookup.videoID)
		return lookup.status, lookup.err
	}, func(status youtube.AIDisclosure, err error) {
		if err != nil {
			log.Printf("playback: AI disclosure unavailable ahead video_id=%s: %v", lookup.videoID, err)
			return
		}
		a.rememberAIDisclosure(lookup.videoID, status)
		a.warmNext()
		a.syncPreload()
	})
}

const aiExcludedReason = "YouTube marks this song as made with AI."

// excludedReason says why the item is skipped: the playback error, and the
// end of the notice that follows "Skipped <title>: ".
func (a *app) excludedReason(item youtube.MusicItem) (reason, notice string) {
	if a.artistBlocks(item) {
		return blockedReason, "you blocked this artist"
	}
	return aiExcludedReason, "YouTube marks it as made with AI"
}

func (a *app) sayExcluded(item youtube.MusicItem) {
	title := strings.TrimSpace(item.Title)
	if title == "" {
		title = "This song"
	}
	_, why := a.excludedReason(item)
	a.say("Skipped " + title + ": " + why)
}

func (a *app) skipExcluded(item youtube.MusicItem) {
	a.sayExcluded(item)
	reason, _ := a.excludedReason(item)
	for range a.queue.len() {
		next, ok := a.queue.next(a.settings.AutoPlay, a.repeat.Peek())
		if !ok {
			if a.settings.AutoPlay && a.aiRefills < maxAIRefills {
				a.aiRefills++
				a.playErr.Set(reason)
				a.rawPlayErr = reason
				a.upNext.waiting = true
				a.finishEpisodeProgress(false)
				a.player.Stop()
				a.syncSystemMedia()
				a.ensureUpNext()
				return
			}
			break
		}
		candidate := a.queue.moveTo(next)
		if !a.excludesItem(candidate) {
			a.startTrack(candidate, true)
			return
		}
	}
	a.current.Set(a.queue.current())
	a.total.Set(parseDuration(a.current.Peek().Duration))
	a.scrub = 0
	a.playErr.Set(reason)
	a.rawPlayErr = reason
	a.stopAtQueueEnd()
}
