package main

import (
	"math/rand/v2"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/playstate"
	"github.com/elianiva/meiro/youtube"
)

const autoplayQueueLimit = 100

// queue is the queue of songs as state: a store holding a queueData, which
// the methods below change with Update and read with Peek. What shows the
// queue (the queue panel, its rows, the clear button) follows it with
// Select, so a change wakes only what read the part that changed. Writes
// belong to the main thread, as a signal's.
type queue struct {
	st *ui.Store[queueData]
	// at is the index of the song playing, for the rows that show it.
	playing *ui.Memo[int]
	// listed is the rows of the queue by key, made when asked for and dropped
	// by the next edit.
	listed *queueRows
}

func newQueue() queue {
	st := ui.NewStore(newQueueData())
	return queue{st: st, playing: st.Select(func(d *queueData) int { return d.index })}
}

// edit runs fn on the queue's data in an Update. It drops the listed rows
// before the Update wakes what reads them.
func (q *queue) edit(fn func(d *queueData)) {
	q.st.Update(func(d *queueData) {
		fn(d)
		q.listed = nil
	})
}

// data is the queue's data as it stands, to read, not to write: it shares
// its slices and maps with the queue.
func (q *queue) data() queueData { return q.st.Peek() }

func (q *queue) len() int                         { return len(q.st.Peek().items) }
func (q *queue) index() int                       { return q.st.Peek().index }
func (q *queue) recStart() int                    { return q.st.Peek().recStart }
func (q *queue) source() string                   { return q.st.Peek().source }
func (q *queue) items() []youtube.MusicItem       { return q.st.Peek().items }
func (q *queue) generated() map[string]struct{}   { return q.st.Peek().generated }
func (q *queue) playNext() string                 { return q.st.Peek().playNext }
func (q *queue) playlistMore() string             { return q.st.Peek().playlistMore }
func (q *queue) shuffleKept() []youtube.MusicItem { return q.st.Peek().shuffleKept }

func (q *queue) setItems(items []youtube.MusicItem) { q.edit(func(d *queueData) { d.items = items }) }

func (q *queue) setIndex(index int) { q.edit(func(d *queueData) { d.index = index }) }

func (q *queue) setRecStart(recStart int) { q.edit(func(d *queueData) { d.recStart = recStart }) }

func (q *queue) setPlaylistMore(token string) { q.edit(func(d *queueData) { d.playlistMore = token }) }

func (q *queue) hasDivider() bool               { d := q.data(); return d.hasDivider() }
func (q *queue) current() youtube.MusicItem     { d := q.data(); return d.current() }
func (q *queue) at(index int) youtube.MusicItem { d := q.data(); return d.at(index) }
func (q *queue) remaining() int                 { d := q.data(); return d.remaining() }
func (q *queue) limit(autoPlay bool) int        { d := q.data(); return d.limit(autoPlay) }
func (q *queue) find(videoID string) int        { d := q.data(); return d.find(videoID) }
func (q *queue) rows() int                      { d := q.data(); return d.rows() }
func (q *queue) isDivider(row int) bool         { d := q.data(); return d.isDivider(row) }
func (q *queue) trackAt(row int) (int, bool)    { d := q.data(); return d.trackAt(row) }
func (q *queue) rowOf(index int) int            { d := q.data(); return d.rowOf(index) }
func (q *queue) mark() queueMark                { d := q.data(); return d.mark() }
func (q *queue) state(position time.Duration) playstate.State {
	d := q.data()
	return d.state(position)
}

func (q *queue) next(autoPlay bool, repeat repeatMode) (int, bool) {
	d := q.data()
	return d.next(autoPlay, repeat)
}

func (q *queue) nextEligible(autoPlay bool, repeat repeatMode, skipDisliked bool) (int, bool) {
	d := q.data()
	return d.nextEligible(autoPlay, repeat, skipDisliked)
}

func (q *queue) each(fn func(*youtube.MusicItem)) { q.edit(func(d *queueData) { d.each(fn) }) }
func (q *queue) replace(item youtube.MusicItem, tracks []youtube.MusicItem, index int, source string) {
	q.edit(func(d *queueData) { d.replace(item, tracks, index, source) })
}
func (q *queue) restore(s playstate.State) { q.edit(func(d *queueData) { d.restore(s) }) }
func (q *queue) moveTo(index int) (item youtube.MusicItem) {
	q.edit(func(d *queueData) { item = d.moveTo(index) })
	return item
}

func (q *queue) insert(item youtube.MusicItem, playNext, autoPlay bool) (position int) {
	q.edit(func(d *queueData) { position = d.insert(item, playNext, autoPlay) })
	return position
}

func (q *queue) appendPlaylist(items []youtube.MusicItem, shuffle bool) {
	q.edit(func(d *queueData) { d.appendPlaylist(items, shuffle) })
}

func (q *queue) remove(index int) (removed bool) {
	q.edit(func(d *queueData) { removed = d.remove(index) })
	return removed
}

// removeAll removes the tracks at indices, given from the last to the first,
// in one edit.
func (q *queue) removeAll(indices []int) {
	q.edit(func(d *queueData) {
		for _, index := range indices {
			d.remove(index)
		}
	})
}

func (q *queue) dropMarkedAI(exclude func(youtube.MusicItem) bool) (removed bool) {
	q.edit(func(d *queueData) { removed = d.dropMarkedAI(exclude) })
	return removed
}

func (q *queue) clearUpcoming() (cleared bool) {
	q.edit(func(d *queueData) { cleared = d.clearUpcoming() })
	return cleared
}

func (q *queue) shift(index, delta int) (moved bool) {
	q.edit(func(d *queueData) { moved = d.shift(index, delta) })
	return moved
}

func (q *queue) moveRows(rows []int, to int) (moved bool) {
	q.edit(func(d *queueData) { moved = d.moveRows(rows, to) })
	return moved
}
func (q *queue) regenerate() { q.edit((*queueData).regenerate) }
func (q *queue) appendGenerated(items []youtube.MusicItem) {
	q.edit(func(d *queueData) { d.appendGenerated(items) })
}
func (q *queue) shuffleQueue() { q.edit((*queueData).shuffleQueue) }
func (q *queue) restoreQueue() { q.edit((*queueData).restoreQueue) }

// queueData is what the queue holds, with the logic that works on it. The
// queue's methods run it inside an Update.
type queueData struct {
	items        []youtube.MusicItem
	index        int
	recStart     int
	generated    map[string]struct{}
	playNext     string
	shuffleKept  []youtube.MusicItem
	source       string
	playlistMore string
}

const noRecommendations = -1

func (q *queueData) hasRecommendations() bool { return q.recStart != noRecommendations }

func newQueueData() queueData {
	return queueData{recStart: noRecommendations, generated: map[string]struct{}{}}
}

func (q *queueData) current() youtube.MusicItem {
	if q.index < 0 || q.index >= len(q.items) {
		return youtube.MusicItem{}
	}
	return q.items[q.index]
}

func (q *queueData) each(fn func(*youtube.MusicItem)) {
	for i := range q.items {
		fn(&q.items[i])
	}
}

func (q *queueData) at(index int) youtube.MusicItem { return q.items[index] }

func (q *queueData) remaining() int { return len(q.items) - q.index - 1 }

func (q *queueData) replace(item youtube.MusicItem, tracks []youtube.MusicItem, index int, source string) {
	*q = newQueueData()
	q.items, q.source = slices.Clone(tracks), source
	if index < 0 || index >= len(q.items) || q.items[index].VideoID != item.VideoID {
		index = slices.IndexFunc(q.items, func(t youtube.MusicItem) bool { return t.VideoID == item.VideoID })
	}
	if index < 0 {
		q.items, index = []youtube.MusicItem{item}, 0
	}
	q.index = index
}

func (q *queueData) limit(autoPlay bool) int {
	if !autoPlay && q.hasRecommendations() {
		return q.recStart
	}
	return len(q.items)
}

func (q *queueData) next(autoPlay bool, repeat repeatMode) (int, bool) {
	if q.playNext != "" {
		for i := max(q.index+1, 0); i < len(q.items); i++ {
			if q.items[i].VideoID == q.playNext {
				return i, true
			}
		}
	}
	limit := q.limit(autoPlay)
	switch {
	case limit == 0 || q.index >= limit:
		return 0, false
	case q.index+1 < limit:
		return q.index + 1, true
	case repeat == repeatQueue:
		return 0, true
	}
	return 0, false
}

func (q *queueData) nextEligible(autoPlay bool, repeat repeatMode, skipDisliked bool) (int, bool) {
	if !skipDisliked {
		return q.next(autoPlay, repeat)
	}
	if q.playNext != "" {
		for i := max(q.index+1, 0); i < len(q.items); i++ {
			if q.items[i].VideoID == q.playNext && q.items[i].Like != youtube.Disliked {
				return i, true
			}
		}
	}
	limit := q.limit(autoPlay)
	if limit == 0 || q.index >= limit {
		return 0, false
	}
	for i := max(q.index+1, 0); i < limit; i++ {
		if q.items[i].Like != youtube.Disliked {
			return i, true
		}
	}
	if repeat == repeatQueue {
		for i := 0; i <= q.index && i < limit; i++ {
			if q.items[i].Like != youtube.Disliked {
				return i, true
			}
		}
	}
	return 0, false
}

func (q *queueData) moveTo(index int) youtube.MusicItem {
	q.index = index
	q.recStart = q.upcomingRecommendations(q.index)
	if q.items[index].VideoID == q.playNext {
		q.playNext = ""
	}
	return q.items[index]
}

// upcomingRecommendations is where the still-upcoming recommendations start
// after index: the trailing run of generated tracks, when it reaches past the
// current track. It is noRecommendations when no recommendation is left
// ahead, including after a recommendation was played and a chosen track was
// added behind it, since that chosen track sits at the end of the queue and
// not under the divider.
func (q *queueData) upcomingRecommendations(index int) int {
	start := len(q.items)
	for start > 0 {
		if _, generated := q.generated[q.items[start-1].VideoID]; !generated {
			break
		}
		start--
	}
	switch {
	case start == len(q.items):
		return noRecommendations
	case start > index:
		return start
	case index+1 < len(q.items):
		return index + 1
	}
	return noRecommendations
}

func (q *queueData) find(videoID string) int {
	return slices.IndexFunc(q.items, func(t youtube.MusicItem) bool { return t.VideoID == videoID })
}

func (q *queueData) insert(item youtube.MusicItem, playNext, autoPlay bool) int {
	position := len(q.items)
	if q.hasRecommendations() {
		if q.index < q.recStart {
			position = q.recStart
		} else {
			position = q.index + 1
			for position < len(q.items) {
				if _, generated := q.generated[q.items[position].VideoID]; generated {
					break
				}
				position++
			}
		}
	}
	if playNext {
		position = q.index + 1
	}
	q.insertAt(item, position)
	if playNext {
		q.playNext = item.VideoID
		if !autoPlay && q.hasRecommendations() && position >= q.recStart {
			q.recStart = position + 1
		}
	}
	return position
}

func (q *queueData) appendPlaylist(items []youtube.MusicItem, shuffle bool) {
	if shuffle && len(q.shuffleKept) == 0 {
		q.shuffleKept = slices.Clone(q.items[:q.limit(false)])
	}
	end := q.limit(false)
	if shuffle {
		q.shuffleKept = append(q.shuffleKept, items...)
	}
	if shuffle && end > q.index {
		q.items = slices.Concat(q.items[:q.index+1], shuffleInto(q.items[q.index+1:end], items), q.items[end:])
	} else {
		q.items = slices.Insert(q.items, end, items...)
		if end <= q.index {
			q.index += len(items)
		}
	}
	if q.hasRecommendations() {
		q.recStart += len(items)
	}
}

// shuffleInto returns queued, in its order, with added at random places in
// random order: every way to do so is as likely as any other, as if each
// were inserted at a random place in turn.
func shuffleInto(queued, added []youtube.MusicItem) []youtube.MusicItem {
	added = slices.Clone(added)
	rand.Shuffle(len(added), func(i, j int) { added[i], added[j] = added[j], added[i] })
	out := make([]youtube.MusicItem, 0, len(queued)+len(added))
	for len(queued) > 0 && len(added) > 0 {
		from := &queued
		if rand.IntN(len(queued)+len(added)) < len(added) {
			from = &added
		}
		out = append(out, (*from)[0])
		*from = (*from)[1:]
	}
	return append(append(out, queued...), added...)
}

func (q *queueData) insertAt(item youtube.MusicItem, position int) {
	position = min(max(position, 0), len(q.items))
	q.items = slices.Insert(q.items, position, item)
	if position <= q.index {
		q.index++
	}
	if q.hasRecommendations() && position <= q.recStart {
		q.recStart++
	}
}

func (q *queueData) remove(index int) bool {
	if index < 0 || index >= len(q.items) || index == q.index {
		return false
	}
	id := q.items[index].VideoID
	q.items = slices.Delete(q.items, index, index+1)
	if index < q.index {
		q.index--
	}
	if id == q.playNext {
		q.playNext = ""
	}
	delete(q.generated, id)
	// Removing a chosen track can join the recommendations around it into
	// one trailing run, so find where they start again.
	q.recStart = q.upcomingRecommendations(q.index)
	return true
}

func (q *queueData) dropMarkedAI(exclude func(youtube.MusicItem) bool) bool {
	removed := false
	for index := len(q.items) - 1; index > q.index; index-- {
		if exclude != nil && exclude(q.items[index]) {
			removed = q.remove(index) || removed
		}
	}
	return removed
}

func (q *queueData) clearUpcoming() bool {
	q.playlistMore = ""
	if q.remaining() < 1 {
		return false
	}
	q.items = slices.Clone(q.items[:q.index+1])
	q.playNext = ""
	q.recStart = noRecommendations
	q.generated = map[string]struct{}{}
	return true
}

func (q *queueData) shift(index, delta int) bool {
	target := index + delta
	if index < 0 || index >= len(q.items) || target < 0 || target >= len(q.items) {
		return false
	}
	to := q.rowOf(target)
	if delta > 0 {
		to++
	}
	return q.moveRows([]int{q.rowOf(index)}, to)
}

func (q *queueData) regenerate() {
	q.generated = map[string]struct{}{}
	if !q.hasRecommendations() {
		return
	}
	for _, item := range q.items[q.recStart:] {
		if item.VideoID != "" {
			q.generated[item.VideoID] = struct{}{}
		}
	}
}

const sameSongTolerance = 3 * time.Second

type songID struct{ title, artist string }

func songIDOf(item youtube.MusicItem) songID {
	return songID{normalizeName(item.Title), normalizeName(item.Artist)}
}

func normalizeName(text string) string {
	var b strings.Builder
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func noteVersion(versions map[songID][]time.Duration, item youtube.MusicItem) {
	if key := songIDOf(item); key.title != "" {
		versions[key] = append(versions[key], parseDuration(item.Duration))
	}
}

func hasVersion(versions map[songID][]time.Duration, item youtube.MusicItem) bool {
	key := songIDOf(item)
	if key.title == "" {
		return false
	}
	d := parseDuration(item.Duration)
	return slices.ContainsFunc(versions[key], func(o time.Duration) bool {
		return d <= 0 || o <= 0 || (d-o).Abs() <= sameSongTolerance
	})
}

func (q *queueData) appendGenerated(items []youtube.MusicItem) {
	seen := make(map[string]struct{}, len(q.items)+min(len(items), autoplayQueueLimit+1))
	versions := make(map[songID][]time.Duration, len(q.items))
	for _, queued := range q.items {
		if queued.VideoID != "" {
			seen[queued.VideoID] = struct{}{}
		}
		noteVersion(versions, queued)
	}
	fresh := make([]youtube.MusicItem, 0, min(len(items), autoplayQueueLimit+1))
	for _, item := range items {
		if item.VideoID == "" || item.Kind == youtube.KindVideo {
			continue
		}
		if _, exists := seen[item.VideoID]; exists {
			continue
		}
		seen[item.VideoID] = struct{}{}
		if hasVersion(versions, item) {
			continue
		}
		noteVersion(versions, item)
		fresh = append(fresh, item)
		if len(fresh) > autoplayQueueLimit {
			break
		}
	}
	if len(q.generated)+len(fresh) > autoplayQueueLimit && q.index > 0 {
		played := q.index
		for _, queued := range q.items[:played] {
			delete(q.generated, queued.VideoID)
		}
		q.items = slices.Clone(q.items[played:])
		q.index = 0
		if q.hasRecommendations() {
			q.recStart = max(0, q.recStart-played)
		}
	}
	for _, item := range fresh {
		if len(q.generated) >= autoplayQueueLimit {
			break
		}
		if !q.hasRecommendations() {
			q.recStart = len(q.items)
		}
		q.items = append(q.items, item)
		q.generated[item.VideoID] = struct{}{}
	}
}

func (q *queueData) shuffleQueue() {
	if _, generated := q.generated[q.current().VideoID]; generated {
		return
	}
	limit := len(q.items)
	if q.hasRecommendations() && q.recStart < limit {
		limit = q.recStart
	}
	if limit <= 1 || q.index < 0 || q.index >= limit {
		return
	}
	q.shuffleKept = append(q.shuffleKept[:0], q.items[:limit]...)
	current := q.items[q.index]
	rest := make([]youtube.MusicItem, 0, limit-1)
	rest = append(rest, q.items[:q.index]...)
	rest = append(rest, q.items[q.index+1:limit]...)
	rand.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	ordered := make([]youtube.MusicItem, 0, limit)
	ordered = append(ordered, current)
	ordered = append(ordered, rest...)
	copy(q.items[:limit], ordered)
	q.index = 0
	if q.hasRecommendations() {
		q.recStart = limit
	}
}

func (q *queueData) restoreQueue() {
	if len(q.shuffleKept) == 0 {
		return
	}
	limit := len(q.items)
	if q.hasRecommendations() && q.recStart < limit {
		limit = q.recStart
	}
	if limit == 0 {
		return
	}
	playing := ""
	if q.index >= 0 && q.index < limit {
		playing = q.items[q.index].VideoID
	}
	// places are where each song still is in the shuffled queue, first to last.
	places := make(map[string][]int, limit)
	for i, queued := range q.items[:limit] {
		places[queued.VideoID] = append(places[queued.VideoID], i)
	}
	ordered := make([]youtube.MusicItem, 0, limit)
	taken := make([]bool, limit)
	for _, want := range q.shuffleKept {
		if at := places[want.VideoID]; len(at) > 0 {
			ordered = append(ordered, q.items[at[0]])
			taken[at[0]], places[want.VideoID] = true, at[1:]
		}
	}
	for i, queued := range q.items[:limit] {
		if !taken[i] {
			ordered = append(ordered, queued)
		}
	}
	copy(q.items[:limit], ordered)
	q.shuffleKept = q.shuffleKept[:0]
	if playing == "" {
		return
	}
	for i, item := range q.items[:limit] {
		if item.VideoID == playing {
			q.index = i
			break
		}
	}
}

func (q *queueData) hasDivider() bool { return q.recStart > 0 && q.recStart < len(q.items) }

func (q *queueData) rows() int {
	if q.hasDivider() {
		return len(q.items) + 1
	}
	return len(q.items)
}

func (q *queueData) isDivider(row int) bool { return q.hasDivider() && row == q.recStart }

func (q *queueData) trackAt(row int) (int, bool) {
	if q.isDivider(row) {
		return 0, false
	}
	if q.hasDivider() && row > q.recStart {
		row--
	}
	return row, row >= 0 && row < len(q.items)
}

func (q *queueData) rowOf(index int) int {
	if q.hasDivider() && index >= q.recStart {
		return index + 1
	}
	return index
}

func (q *queueData) moveRows(rows []int, to int) bool {
	indices := make([]int, 0, len(rows))
	for _, row := range rows {
		if index, ok := q.trackAt(row); ok {
			indices = append(indices, index)
		}
	}
	if len(indices) == 0 {
		return false
	}
	toIndex := to
	if q.hasDivider() && to > q.recStart {
		toIndex--
	}
	if q.index < 0 || q.index >= len(q.items) {
		return false
	}
	if q.hasDivider() {
		// The recommendations stay the rows under the divider: a drag of
		// chosen rows stops at the divider and a drag of recommendations
		// starts there, so neither side is left holding the other's rows.
		generated := 0
		for _, index := range indices {
			if _, ok := q.generated[q.items[index].VideoID]; ok {
				generated++
			}
		}
		switch {
		case generated == 0 && toIndex > q.recStart:
			toIndex = q.recStart
		case generated == len(indices) && toIndex < q.recStart:
			toIndex = q.recStart
		case generated != 0 && generated != len(indices):
			return false
		}
	}
	q.items, q.index = reorder(q.items, indices, toIndex, q.index)
	q.recStart = q.upcomingRecommendations(q.index)
	return true
}

func reorder(items []youtube.MusicItem, indices []int, to, current int) ([]youtube.MusicItem, int) {
	at := make(map[int]struct{}, len(indices))
	for _, index := range indices {
		if index >= 0 && index < len(items) {
			at[index] = struct{}{}
		}
	}
	moving := make([]youtube.MusicItem, 0, len(at))
	rest := make([]youtube.MusicItem, 0, len(items))
	var currentOffset int
	for i, item := range items {
		if _, ok := at[i]; ok {
			if i == current {
				currentOffset = len(moving)
			}
			moving = append(moving, item)
		} else {
			if i == current {
				currentOffset = len(rest)
			}
			rest = append(rest, item)
		}
	}
	insert := to
	for index := range at {
		if index < to {
			insert--
		}
	}
	insert = min(max(insert, 0), len(rest))
	if _, ok := at[current]; ok {
		currentOffset += insert
	} else if currentOffset >= insert {
		currentOffset += len(moving)
	}
	return slices.Concat(rest[:insert], moving, rest[insert:]), currentOffset
}

type repeatMode uint8

const (
	repeatOff repeatMode = iota
	repeatQueue
	repeatTrack
)

func (m repeatMode) next() repeatMode { return (m + 1) % (repeatTrack + 1) }
