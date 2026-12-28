package main

import (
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
	edits  int // the queue's count when it was last saved
	lastAt time.Duration
	// written is set once this run has written the queue, so its file is the
	// one that a position belongs to.
	written bool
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
	a.playSave.writer.Path = path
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
	a.playSave.edits, a.playSave.lastAt = a.queue.edits, position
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

// savePlayback writes the queue if it was edited, which a change of song is
// too, and only the position if that moved by step. A step of 0, at quit,
// writes everything, so the queue's file alone tells where playback was.
func (a *app) savePlayback(step time.Duration) {
	if a.current.Peek().VideoID == "" || a.queue.len() == 0 {
		return
	}
	s, position := &a.playSave, a.playbackPosition()
	edited, moved := a.queue.edits != s.edits, position-s.lastAt
	if !edited && moved > -step && moved < step {
		return
	}
	s.edits, s.lastAt = a.queue.edits, position
	if !edited && s.written && step > 0 {
		s.writer.SavePosition(position)
		return
	}
	s.written = true
	state := a.queue.state(position)
	state.Episodes = a.episodes
	s.writer.Save(state)
}

const episodeStartGuard = 30 * time.Second

const episodeEndGuard = time.Minute
