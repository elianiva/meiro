package main

import (
	"testing"

	"pgregory.net/rapid"

	"github.com/elianiva/meiro/youtube"
)

func TestRouteTableIsComplete(t *testing.T) {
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
}

func TestRoutesMatchTheirOwnPaths(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		id := rapid.StringOfN(rapid.RuneFrom([]rune("abcXYZ019 _-+/%#?&")), 1, 12, -1).Draw(t, "id")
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
	rapid.Check(t, func(t *rapid.T) {
		tail := rapid.StringOfN(rapid.RuneFrom([]rune("abcXYZ019_- ")), 1, 10, -1).Draw(t, "tail")
		if r, _ := matchRoute(rapid.SampledFrom([]string{"/x" + tail, "/home/" + tail, "/album/" + tail + "/" + tail, "/album/", "/"}).Draw(t, "path")); r.id != routeNotFound {
			t.Fatalf("a path no route names matched %s", r.pattern)
		}
	})
}
