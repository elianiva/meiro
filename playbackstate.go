package main

import (
	"hash/maphash"
	"slices"
	"time"

	"github.com/elianiva/meiro/internal/playstate"
	"github.com/elianiva/meiro/youtube"
)

const persistInterval = 5 * time.Second

const positionStep = 5 * time.Second

const restoreEndGuard = 2 * time.Second

type playbackSave struct {
	writer playstate.Writer
	last   queueMark
	lastAt time.Duration
	saved  bool
	// written is set once this run has saved the queue, from the song at start
	// on. Until the queue changes, only the place in it is saved.
	written bool
	start   int
}

type queueMark struct {
	tracks       uint64
	index        int
	recStart     int
	playNext     string
	source       string
	playlistMore string
}

var markSeed = maphash.MakeSeed()

// mark tells whether what state saves has changed.
func (q *queueData) mark() queueMark {
	var h maphash.Hash
	h.SetSeed(markSeed)
	for _, item := range q.items {
		// These are not saved, except that a song is disliked.
		item.Description, item.ProgressPercent, item.Library = "", 0, nil
		if item.Like != youtube.Disliked {
			item.Like = youtube.LikeUnknown
		}
		maphash.WriteComparable(&h, item)
	}
	return queueMark{h.Sum64(), q.index, q.recStart, q.playNext, q.source, q.playlistMore}
}

func (q *queueData) dislikes() []string {
	var ids []string
	for _, item := range q.items {
		if item.Like == youtube.Disliked && !slices.Contains(ids, item.VideoID) {
			ids = append(ids, item.VideoID)
		}
	}
	return ids
}

func (q *queueData) state(position time.Duration) playstate.State {
	return playstate.State{
		Items: q.items, Index: q.index, RecStart: q.recStart,
		PlayNext: q.playNext, Source: q.source, Position: position, PlaylistMore: q.playlistMore,
		Dislikes: q.dislikes(),
	}.Window()
}

func (q *queueData) restore(s playstate.State) {
	*q = newQueueData()
	q.items = slices.Clone(s.Items)
	for i := range q.items {
		if slices.Contains(s.Dislikes, q.items[i].VideoID) {
			q.items[i].Like = youtube.Disliked
		}
	}
	q.index, q.recStart, q.playNext, q.source = s.Index, s.RecStart, s.PlayNext, s.Source
	q.playlistMore = s.PlaylistMore
	q.regenerate()
	for i := len(q.items) - 1; i > q.index; i-- {
		item := q.items[i]
		if _, generated := q.generated[item.VideoID]; generated && item.Kind == youtube.KindVideo {
			q.remove(i)
		}
	}
	q.recStart = q.upcomingRecommendations(q.index)
}

func (a *app) restorePlayback(path string) {
	a.playSave.writer.Path, a.playSave.written = path, false
	s := playstate.Load(path)
	a.episodes = s.Episodes
	if s.Empty() {
		return
	}
	a.queue.restore(s)
	if a.filtering() {
		a.queue.dropMarkedAI(a.excludesItem)
	}
	item := a.queue.current()
	a.current.Set(item)
	a.total.Set(parseDuration(item.Duration))
	position := s.Position
	if a.total.Peek() > 0 && position >= a.total.Peek()-restoreEndGuard {
		position = 0
	}
	a.scrub, a.resumeID = position.Seconds(), item.VideoID
	a.resetUpNext(youtube.UpNextOptions{VideoID: item.VideoID})
	a.playSave.last, a.playSave.lastAt, a.playSave.saved = a.queue.mark(), position, true
}

func (a *app) playbackPosition() time.Duration {
	switch {
	case a.player.Active():
		return a.player.Position()
	case a.resumeID != "" && a.resumeID == a.current.Peek().VideoID:
		return time.Duration(a.scrub * float64(time.Second))
	}
	return 0
}

func (a *app) persistPlayback() { a.savePlayback(positionStep) }

func (a *app) savePlayback(step time.Duration) {
	if a.current.Peek().VideoID == "" || a.queue.len() == 0 {
		return
	}
	s := &a.playSave
	mark, position := a.queue.mark(), a.playbackPosition()
	moved := position - s.lastAt
	if s.saved && mark == s.last && moved > -step && moved < step {
		return
	}
	was := s.last
	was.index = mark.index
	start := max(mark.index-playstate.MaxHistoryItems, 0)
	moveOnly := s.written && was == mark && start >= s.start
	s.last, s.lastAt, s.saved = mark, position, true
	if moveOnly {
		s.writer.SavePlace(playstate.Place{Index: mark.index - s.start, VideoID: a.queue.current().VideoID, Position: position, Episodes: a.episodes})
		return
	}
	s.written, s.start = true, start
	state := a.queue.state(position)
	state.Episodes = a.episodes
	s.writer.Save(state)
}

const episodeStartGuard = 30 * time.Second

const episodeEndGuard = time.Minute
