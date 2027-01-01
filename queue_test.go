package main

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/youtube"
)

func queueFail(t *tear.T, cond bool, format string, args ...any) {
	if cond {
		t.Fatalf(format, args...)
	}
}

func recommendedIDs(items []youtube.MusicItem) map[string]struct{} {
	out := map[string]struct{}{}
	for _, item := range items {
		if item.Recommended {
			out[item.VideoID] = struct{}{}
		}
	}
	return out
}

func TestQueueActionsPreserveTheModel(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		type modelT struct {
			items     []string
			index     int
			generated map[string]struct{}
		}
		m := modelT{items: []string{"a", "b", "c", "d"}, generated: map[string]struct{}{}}
		q, base := newQueue(), tracks("a", "b", "c", "d")
		q.replace(base[0], base, 0, "Album")
		n := 0
		nextID := func(prefix string) string { n++; return prefix + strconv.Itoa(n) }
		makeItem := func(id string) youtube.MusicItem {
			item := youtube.MusicItem{VideoID: id, Title: "Track " + id, Duration: "2:00"}
			if strings.HasPrefix(id, "ai") {
				item.AIDisclosure = youtube.AIAlteredOrGenerated
			}
			return item
		}
		recommended := func() map[string]struct{} { return recommendedIDs(q.items()) }
		isGenerated := func(id string) bool { _, ok := m.generated[id]; return ok }
		trailingGenerated := func() int {
			start := len(m.items)
			for start > 0 && isGenerated(m.items[start-1]) {
				start--
			}
			return start
		}
		recStartAt := func(index int) int {
			start := trailingGenerated()
			switch {
			case start == len(m.items):
				return noRecommendations
			case start > index:
				return start
			case index+1 < len(m.items):
				return index + 1
			}
			return noRecommendations
		}
		hasDivider := func() bool { r := recStartAt(m.index); return r > 0 && r < len(m.items) }
		removeModel := func(index int) bool {
			if index < 0 || index >= len(m.items) || index == m.index {
				return false
			}
			id := m.items[index]
			m.items = slices.Delete(m.items, index, index+1)
			if index < m.index {
				m.index--
			}
			delete(m.generated, id)
			return true
		}
		moveRow := func(from, to int) bool {
			divider, recStart := hasDivider(), recStartAt(m.index)
			if divider && from == recStart {
				return false
			}
			index := from
			if divider && from > recStart {
				index--
			}
			if index < 0 || index >= len(m.items) {
				return false
			}
			toIndex := to
			if divider && to > recStart {
				toIndex--
			}
			moving := m.items[index]
			if divider {
				_, gen := m.generated[moving]
				if gen && toIndex < recStart {
					toIndex = recStart
				}
				if !gen && toIndex > recStart {
					toIndex = recStart
				}
			}
			rest := slices.Delete(slices.Clone(m.items), index, index+1)
			insert := toIndex
			if index < toIndex {
				insert--
			}
			insert = min(max(insert, 0), len(rest))
			m.items = slices.Insert(rest, insert, moving)
			cur := m.index
			if cur == index {
				cur = insert
			} else {
				if index < cur {
					cur--
				}
				if cur >= insert {
					cur++
				}
			}
			m.index = cur
			return true
		}
		check := func(t *tear.T) {
			got := ids(q.items())
			queueFail(t, !slices.Equal(got, m.items) || q.index() != m.index || q.current().VideoID != m.items[m.index], "queue %v at %d (%q); model %v at %d", got, q.index(), q.current().VideoID, m.items, m.index)
			queueFail(t, q.recStart() != recStartAt(m.index) || !maps.Equal(recommended(), m.generated) || len(recommended()) > autoplayQueueLimit, "recStart=%d generated=%d; model %d %d", q.recStart(), len(recommended()), recStartAt(m.index), len(m.generated))
			for row := range q.rows() {
				want := "queue-recommendations"
				if index, ok := q.trackAt(row); ok {
					want = itemKey("queue", q.at(index)) + "#0"
				}
				at, ok := q.rowKeys().row[want]
				queueFail(t, queueRowKey(&q, row) != want || !ok || at != row, "row %d has key %q and %q is at %d, want them to match", row, queueRowKey(&q, row), want, at)
			}
		}
		t.Repeat(map[string]func(*tear.T){
			"": check,
			"replace": func(t *tear.T) {
				chosen := make([]youtube.MusicItem, tear.IntRange(1, 5).Draw(t, "size"))
				for i := range chosen {
					chosen[i] = makeItem(nextID("r"))
				}
				index, solo := tear.IntRange(0, len(chosen)-1).Draw(t, "index"), tear.Bool().Draw(t, "solo")
				item := chosen[index]
				if solo {
					item = makeItem(nextID("solo"))
				}
				q.replace(item, chosen, index, "Album")
				m.generated = map[string]struct{}{}
				m.items, m.index = ids(chosen), index
				if solo {
					m.items, m.index = []string{item.VideoID}, 0
				}
			},
			"insert": func(t *tear.T) {
				prefix := "i"
				if tear.Bool().Draw(t, "ai") {
					prefix = "ai"
				}
				item := makeItem(nextID(prefix))
				position, recStart := len(m.items), recStartAt(m.index)
				if recStart != -1 {
					if m.index < recStart {
						position = recStart
					} else {
						for position = m.index + 1; position < len(m.items) && !isGenerated(m.items[position]); position++ {
						}
					}
				}
				got := q.insert(item, false, false)
				queueFail(t, got != position, "insert at %d, want %d", got, position)
				m.items = slices.Insert(m.items, position, item.VideoID)
				if position <= m.index {
					m.index++
				}
			},
			"moveTo": func(t *tear.T) {
				index := tear.IntRange(0, len(m.items)-1).Draw(t, "index")
				q.moveTo(index)
				m.index = index
			},
			"next": func(t *tear.T) {
				autoPlay := tear.Bool().Draw(t, "autoPlay")
				repeat := tear.SampledFrom([]repeatMode{repeatOff, repeatQueue, repeatTrack}).Draw(t, "repeat")
				got, ok := q.next(autoPlay, repeat)
				want, wantOK := 0, false
				limit := len(m.items)
				if recStart := recStartAt(m.index); !autoPlay && recStart != -1 {
					limit = recStart
				}
				if limit != 0 && m.index < limit {
					if m.index+1 < limit {
						want, wantOK = m.index+1, true
					} else if repeat == repeatQueue {
						want, wantOK = 0, true
					}
				}
				queueFail(t, got != want || ok != wantOK, "next(%v, %d) = %d, %v; want %d, %v", autoPlay, repeat, got, ok, want, wantOK)
			},
			"appendGenerated": func(t *tear.T) {
				candidates := make([]youtube.MusicItem, tear.OneOf(tear.IntRange(0, 5), tear.IntRange(autoplayQueueLimit-3, autoplayQueueLimit+5)).Draw(t, "count"))
				for i := range candidates {
					id := nextID("g")
					candidates[i] = youtube.MusicItem{VideoID: id, Title: "Generated " + id, Artist: "Artist " + id, Duration: "3:00"}
				}
				q.appendGenerated(candidates)
				fresh := ids(candidates)
				if len(m.generated)+len(fresh) > autoplayQueueLimit && m.index > 0 {
					for _, id := range m.items[:m.index] {
						delete(m.generated, id)
					}
					m.items = slices.Clone(m.items[m.index:])
					m.index = 0
				}
				for _, id := range fresh {
					if len(m.generated) >= autoplayQueueLimit {
						break
					}
					m.items = append(m.items, id)
					m.generated[id] = struct{}{}
				}
			},
			"moveRows": func(t *tear.T) {
				rows := len(m.items)
				if hasDivider() {
					rows++
				}
				from, to := tear.IntRange(0, rows-1).Draw(t, "from"), tear.IntRange(0, rows-1).Draw(t, "to")
				recStart := recStartAt(m.index)
				if hasDivider() && tear.Bool().Draw(t, "divider") {
					from = recStart
				}
				got, want := q.moveRows([]int{from}, to), moveRow(from, to)
				queueFail(t, got != want, "moveRows(%d, %d) = %v, want %v", from, to, got, want)
			},
			"remove": func(t *tear.T) {
				index := tear.IntRange(-1, len(m.items)).Draw(t, "index")
				got, want := q.remove(index), removeModel(index)
				queueFail(t, got != want, "remove(%d) = %v, want %v", index, got, want)
			},
			"removeAll": func(t *tear.T) {
				indices := tear.SliceOfNDistinct(tear.IntRange(0, len(m.items)-1), 0, len(m.items), tear.ID).Draw(t, "indices")
				slices.SortFunc(indices, func(a, b int) int { return b - a })
				q.removeAll(indices)
				for _, index := range indices {
					removeModel(index)
				}
			},
			"appendPlaylist": func(t *tear.T) {
				added := make([]youtube.MusicItem, tear.IntRange(0, 6).Draw(t, "size"))
				for i := range added {
					added[i] = makeItem(nextID("p"))
				}
				before, end := slices.Clone(m.items), len(m.items)
				if recStart := recStartAt(m.index); recStart != -1 {
					end = recStart
				}
				playing := m.items[m.index]
				m.items = slices.Insert(m.items, end, ids(added)...)
				m.index = slices.Index(m.items, playing)
				shuffle := tear.Bool().Draw(t, "shuffle")
				q.appendPlaylist(added, shuffle)
				if !shuffle {
					return
				}
				got := ids(q.items())
				isNew := func(id string) bool { return slices.Contains(ids(added), id) }
				kept := slices.DeleteFunc(slices.Clone(got), isNew)
				first, last := slices.IndexFunc(got, isNew), len(got)-1
				for last >= 0 && !isNew(got[last]) {
					last--
				}
				queueFail(t, !slices.Equal(kept, before) || len(got) != len(m.items) || q.current().VideoID != playing, "a shuffled append of %v made %v into %v, playing %q", ids(added), before, got, q.current().VideoID)
				queueFail(t, first >= 0 && (last >= end+len(added) || end > q.index() && first <= q.index()), "a shuffled append put songs outside what is next: %v at %d", got, q.index())
				q.restoreQueue()
			},
			"shuffle": func(t *tear.T) {
				before, beforeIndex, beforeRec := slices.Clone(m.items), m.index, recStartAt(m.index)
				limit := len(m.items)
				if beforeRec != -1 && beforeRec < limit {
					limit = beforeRec
				}
				_, currentGenerated := m.generated[m.items[m.index]]
				active := !currentGenerated && limit > 1 && m.index >= 0 && m.index < limit
				q.shuffleQueue()
				got := ids(q.items())
				if !active {
					queueFail(t, !slices.Equal(got, before) || q.index() != beforeIndex || q.recStart() != beforeRec, "shuffle changed %v at %d into %v at %d", before, beforeIndex, got, q.index())
					return
				}
				queueFail(t, len(got) != len(before) || q.index() != 0 || got[0] != before[beforeIndex] || !slices.Equal(got[limit:], before[limit:]) || !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(before))), "shuffle broke %v into %v at %d", before, got, q.index())
				q.restoreQueue()
				queueFail(t, !slices.Equal(ids(q.items()), before) || q.index() != beforeIndex || q.recStart() != beforeRec, "restore left %v at %d, want %v at %d", ids(q.items()), q.index(), before, beforeIndex)
			},
			"dropMarkedAI": func(t *tear.T) {
				got, want := q.dropMarkedAI(func(item youtube.MusicItem) bool { return item.AIDisclosure == youtube.AIAlteredOrGenerated }), false
				for i := len(m.items) - 1; i > m.index; i-- {
					if strings.HasPrefix(m.items[i], "ai") {
						want = removeModel(i) || want
					}
				}
				queueFail(t, got != want, "dropMarkedAI = %v, want %v", got, want)
			},
		})
	})
}

func TestRemovingManySongsKeepsTheRest(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		// Few ids, so a song is often in the queue more than once.
		list := tracks(tear.SliceOfN(tear.SampledFrom([]string{"a", "b", "c", "d", "e"}), 1, 12).Draw(t, "ids")...)
		index := tear.IntRange(0, len(list)-1).Draw(t, "index")
		q := newQueue()
		q.replace(list[index], list, index, "Album")
		upNext := tear.SampledFrom([]string{"", "a", "b"}).Draw(t, "upNext")
		if upNext != "" {
			q.insert(tracks(upNext)[0], true, true)
		}
		before, all := slices.Clone(q.items()), q.items()
		chosen := tear.SampledFrom([]func(int) bool{
			func(int) bool { return true },
			func(int) bool { return tear.Bool().Draw(t, "chosen") },
		}).Draw(t, "which")
		ai := tear.Bool().Draw(t, "ai")
		var indices []int
		var want []string
		wantIndex, wantNext := 0, upNext
		for i := len(before) - 1; i >= 0; i-- {
			if i != index && (i > index || !ai) && chosen(i) {
				indices = append(indices, i)
				if before[i].VideoID == upNext {
					wantNext = ""
				}
				continue
			}
			want = append(want, before[i].VideoID)
			if i < index {
				wantIndex++
			}
		}
		slices.Reverse(want)
		if ai {
			q.each(func(item *youtube.MusicItem) { item.AIDisclosure = youtube.AINone })
			for _, i := range indices {
				all[i].AIDisclosure = youtube.AIAlteredOrGenerated
			}
			got := q.dropMarkedAI(func(item youtube.MusicItem) bool { return item.AIDisclosure == youtube.AIAlteredOrGenerated })
			queueFail(t, got != (len(indices) > 0), "dropMarkedAI = %v with %d songs marked", got, len(indices))
		} else {
			q.removeAll(indices)
		}
		queueFail(t, !slices.Equal(ids(q.items()), want) || q.index() != wantIndex || q.data().playNext != wantNext, "removing %v from %v at %d left %v at %d, next %q; want %v at %d, next %q", indices, ids(before), index, ids(q.items()), q.index(), q.data().playNext, want, wantIndex, wantNext)
		for _, item := range all[q.len():] {
			queueFail(t, item.VideoID != "", "the queue still holds %q, which it removed", item.VideoID)
		}
	})
}

func TestRemovingAChosenTrackJoinsTheRecommendationsAroundIt(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		q, base := newQueue(), tracks("a", "b")
		q.replace(base[0], base, 0, "Album")
		q.appendGenerated([]youtube.MusicItem{
			{VideoID: "g1", Title: "Generated g1", Artist: "Artist g1", Duration: "3:00"},
			{VideoID: "g2", Title: "Generated g2", Artist: "Artist g2", Duration: "3:00"},
		})
		q.moveTo(2)
		if got := q.insert(youtube.MusicItem{VideoID: "i1", Title: "Track i1", Duration: "2:00"}, false, false); got != 3 {
			t.Fatalf("insert at %d, want 3", got)
		}
		q.moveTo(0)
		if got := q.recStart(); got != 4 {
			t.Fatalf("recStart = %d before the remove, want 4", got)
		}
		if !q.remove(3) {
			t.Fatal("remove(3) = false")
		}
		if got, want := ids(q.items()), []string{"a", "b", "g1", "g2"}; !slices.Equal(got, want) {
			t.Fatalf("queue %v, want %v", got, want)
		}
		if got := q.recStart(); got != 2 {
			t.Fatalf("recStart = %d, want 2: g1 sits above the divider", got)
		}
		if got := q.insert(youtube.MusicItem{VideoID: "i2", Title: "Track i2", Duration: "2:00"}, false, false); got != 2 {
			t.Fatalf("insert at %d, want 2, before the recommendations", got)
		}
	})
}

func TestAppendGeneratedSkipsVersionsVideosAndDuplicates(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		titles, artists := []string{"Nostalgia", "NOSTALGIA!", "Other", "Alpha"}, []string{"Kenshi", "kenshi", "Another"}
		secs := map[string]int{"": 0, "1:00": 60, "3:16": 196, "3:17": 197, "5:30": 330}
		gen := func(t *tear.T, id string) youtube.MusicItem {
			item := youtube.MusicItem{VideoID: id, Title: tear.SampledFrom(titles).Draw(t, "title"), Artist: tear.SampledFrom(artists).Draw(t, "artist"), Duration: tear.SampledFrom([]string{"", "1:00", "3:16", "3:17", "5:30"}).Draw(t, "duration")}
			if tear.Bool().Draw(t, "video") {
				item.Kind = youtube.KindVideo
			}
			return item
		}
		existing := []youtube.MusicItem{{VideoID: "a", Title: "Alpha", Artist: "Another", Duration: "1:00"}}
		for i := range tear.IntRange(0, 3).Draw(t, "existing") {
			existing = append(existing, gen(t, "e"+strconv.Itoa(i)))
		}
		q, current := newQueue(), slices.Clone(existing)
		q.replace(existing[0], existing, 0, "Mix")
		norm := func(text string) string { return strings.ToLower(strings.ReplaceAll(text, "!", "")) }
		appendExpected := func(candidates []youtube.MusicItem) {
			seen, versions := map[string]bool{}, map[string][]int{}
			for _, item := range current {
				if item.VideoID != "" {
					seen[item.VideoID] = true
				}
				if norm(item.Title) != "" {
					key := norm(item.Title) + "/" + norm(item.Artist)
					versions[key] = append(versions[key], secs[item.Duration])
				}
			}
			for _, item := range candidates {
				if item.VideoID == "" || item.Kind == youtube.KindVideo || seen[item.VideoID] {
					continue
				}
				seen[item.VideoID] = true
				if norm(item.Title) != "" {
					key, sec := norm(item.Title)+"/"+norm(item.Artist), secs[item.Duration]
					if slices.ContainsFunc(versions[key], func(other int) bool { return sec == 0 || other == 0 || (sec-other <= 3 && other-sec <= 3) }) {
						continue
					}
					versions[key] = append(versions[key], sec)
				}
				current = append(current, item)
			}
		}
		for batch := range 2 {
			candidates := make([]youtube.MusicItem, tear.IntRange(0, 4).Draw(t, "candidates"))
			for i := range candidates {
				candidates[i] = gen(t, "c"+strconv.Itoa(batch)+"_"+strconv.Itoa(i))
				if tear.Bool().Draw(t, "duplicate") {
					candidates[i].VideoID = candidates[tear.IntRange(0, i).Draw(t, "pick")].VideoID
				} else if tear.Bool().Draw(t, "existing") {
					candidates[i].VideoID = existing[tear.IntRange(0, len(existing)-1).Draw(t, "pick")].VideoID
				}
			}
			q.appendGenerated(candidates)
			appendExpected(candidates)
		}
		got, want := ids(q.items()), ids(current)
		queueFail(t, !slices.Equal(got, want), "queue = %v, want %v", got, want)
		wantRec := -1
		if len(current) > len(existing) {
			wantRec = len(existing)
		}
		queueFail(t, q.recStart() != wantRec || len(recommendedIDs(q.items())) != len(current)-len(existing), "recStart=%d generated=%d, want %d and %d", q.recStart(), len(recommendedIDs(q.items())), wantRec, len(current)-len(existing))
	})
}

func TestNextEligibleMatchesTheModel(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		items := slices.Clone(tracks("a", "b", "c", "d", "e")[:tear.IntRange(1, 5).Draw(t, "size")])
		likes := []youtube.LikeStatus{youtube.LikeUnknown, youtube.Liked, youtube.Indifferent, youtube.Disliked}
		for i := range items {
			items[i].Like = tear.SampledFrom(likes).Draw(t, "like")
		}
		index := tear.IntRange(0, len(items)-1).Draw(t, "index")
		recStart := tear.IntRange(-1, len(items)).Draw(t, "recStart")
		picked := tear.IntRange(0, len(items)-1).Draw(t, "pick")
		playNext := ""
		if tear.Bool().Draw(t, "hasPlayNext") {
			playNext = items[picked].VideoID
		}
		autoPlay, skip := tear.Bool().Draw(t, "autoPlay"), tear.Bool().Draw(t, "skip")
		repeat := tear.SampledFrom([]repeatMode{repeatOff, repeatQueue, repeatTrack}).Draw(t, "repeat")
		q := newQueue()
		q.edit(func(d *queueData) { d.items, d.index, d.recStart = items, index, recStart })
		q.edit(func(d *queueData) { d.playNext = playNext })
		got, ok := q.nextEligible(autoPlay, repeat, skip)
		eligible := func(i int) bool { return !skip || items[i].Like != youtube.Disliked }
		want, wantOK := 0, false
		if playNext != "" {
			for i := max(index+1, 0); i < len(items); i++ {
				if items[i].VideoID == playNext && eligible(i) {
					want, wantOK = i, true
					break
				}
			}
		}
		limit := len(items)
		if !autoPlay && recStart != -1 {
			limit = recStart
		}
		if !wantOK && limit != 0 && index < limit {
			for i := index + 1; i < limit && !wantOK; i++ {
				want, wantOK = i, eligible(i)
			}
			if !wantOK && repeat == repeatQueue {
				for i := 0; i <= index && i < limit && !wantOK; i++ {
					want, wantOK = i, eligible(i)
				}
			}
		}
		if !wantOK {
			want = 0
		}
		queueFail(t, got != want || ok != wantOK, "nextEligible(%v, %d, %v) = %d, %v; want %d, %v", autoPlay, repeat, skip, got, ok, want, wantOK)
	})
}
