package main

import (
	"strconv"
	"testing"

	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/lru"
	"github.com/elianiva/meiro/youtube"
)

func TestRouteTableIsComplete(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		seen, patterns := map[routeID]bool{}, map[string]bool{}
		for _, r := range routes {
			if seen[r.id] || patterns[r.pattern] || (r.heading == nil && !r.isDetail()) {
				t.Fatalf("route %d (%s) is duplicated or has no heading", r.id, r.pattern)
			}
			seen[r.id], patterns[r.pattern] = true, true
		}
		if len(seen) != int(routePodcast) {
			t.Fatalf("routes list %d ids of %d", len(seen), routePodcast)
		}
		for _, kind := range []youtube.TargetKind{youtube.TargetAlbum, youtube.TargetPlaylist, youtube.TargetArtist} {
			if _, ok := detailRoute(kind); !ok {
				t.Fatalf("target kind %d has no page", kind)
			}
		}
	})
}

func TestRoutesMatchTheirOwnPaths(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		id := tear.StringOfN(tear.RuneFrom([]rune("abcXYZ019 _-+/%#?&")), 1, 12, -1).Draw(t, "id")
		for _, r := range routes {
			want := ""
			if r.isDetail() {
				want = id
			}
			for _, path := range []string{r.path(want), r.path(want) + "/"} {
				if got, gotID := matchRoute(path); got.id != r.id || gotID != want {
					t.Fatalf("%s matched %s with id %q, want %d %q", path, got.pattern, gotID, r.id, want)
				}
			}
		}
	})
}

func TestPathsNoRouteNamesAreRejected(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		tail := tear.StringOfN(tear.RuneFrom([]rune("abcXYZ019_- ")), 1, 10, -1).Draw(t, "tail")
		if r, _ := matchRoute(tear.SampledFrom([]string{"/x" + tail, "/home/" + tail, "/album/" + tail + "/" + tail, "/album/", "/"}).Draw(t, "path")); r.id != routeNotFound {
			t.Fatalf("a path no route names matched %s", r.pattern)
		}
	})
}

func TestCachedPagesStayWithinTheirBudget(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := &app{pages: lru.New[string, *pageData](pageCacheLimit)}
		size := tear.OneOf(tear.IntRange(0, 300), tear.IntRange(pageCacheSongs/3, pageCacheSongs*2))
		var visited []int
		for i, songs := range tear.SliceOfN(size, 1, 30).Draw(t, "songs") {
			page, inShelf := newPageData(), tear.IntRange(0, songs).Draw(t, "inShelf")
			page.feed.items = make([]youtube.MusicItem, songs-inShelf)
			page.feed.sections = []youtube.MusicSection{{Items: make([]youtube.MusicItem, inShelf)}}
			a.keepPage(strconv.Itoa(i), page)
			visited = append(visited, songs)
			// The pages kept are the last ones, as many as fit, and always the last.
			want, total := 0, 0
			for want < min(len(visited), pageCacheLimit) {
				if total += visited[len(visited)-1-want]; total > pageCacheSongs && want > 0 {
					break
				}
				want++
			}
			if a.pages.Len() != want {
				t.Fatalf("after pages of %v songs the cache holds %d, want %d", visited, a.pages.Len(), want)
			}
			for back := range want {
				if _, ok := a.pages.Peek(strconv.Itoa(i - back)); !ok {
					t.Fatalf("after pages of %v songs page %d is gone", visited, i-back)
				}
			}
		}
	})
}
