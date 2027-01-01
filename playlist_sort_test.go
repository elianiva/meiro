package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/youtube"
)

func TestPlaylistSortingMatchesAReference(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		type item = youtube.MusicItem
		sections := make([]youtube.MusicSection, tear.IntRange(1, 3).Draw(t, "sections"))
		for i := range sections {
			items := make([]item, tear.IntRange(0, 4).Draw(t, "items"))
			for j := range items {
				if tear.Bool().Draw(t, "tile") {
					items[j] = item{BrowseID: "MPRalbum", Title: "Album tile"}
					continue
				}
				id := fmt.Sprintf("%02d", 10*i+j)
				items[j] = item{VideoID: id, Title: tear.SampledFrom([]string{"Alpha", "alpha", "Bravo", "charlie", "Delta"}).Draw(t, "title") + " " + id, Subtitle: tear.SampledFrom([]string{"Ann", "bob", "Cy", "ann"}).Draw(t, "artist") + " " + id + " • Album", Duration: id + ":00"}
			}
			sections[i] = youtube.MusicSection{Title: "Songs", Kind: "playlist-shelf", ContinuationToken: "next", Items: items}
		}
		field := tear.SampledFrom([]playlistSortField{playlistSortTitle, playlistSortArtist, playlistSortDuration}).Draw(t, "field")
		key := map[playlistSortField]func(it item) string{
			playlistSortTitle:    func(it item) string { return strings.ToLower(it.Title) },
			playlistSortArtist:   func(it item) string { return strings.ToLower(it.Subtitle) },
			playlistSortDuration: func(it item) string { return it.Duration },
		}[field]
		asc, desc := sortPlaylistSections(sections, playlistSort{field: field}), sortPlaylistSections(sections, playlistSort{field: field, desc: true})
		for i, section := range sections {
			tracks := slices.DeleteFunc(slices.Clone(section.Items), func(it item) bool { return !it.IsTrack() })
			slices.SortStableFunc(tracks, func(a, b item) int { return strings.Compare(key(a), key(b)) })
			want, descWant := slices.Clone(section.Items), slices.Clone(section.Items)
			at := 0
			for j, it := range section.Items {
				if it.IsTrack() {
					want[j], descWant[j] = tracks[at], tracks[len(tracks)-1-at]
					at++
				}
			}
			if !slices.Equal(asc[i].Items, want) || !slices.Equal(desc[i].Items, descWant) || !slices.Equal(sortPlaylistSections(sections, playlistSort{})[i].Items, section.Items) || asc[i].Title != section.Title || asc[i].Kind != section.Kind || asc[i].ContinuationToken != section.ContinuationToken {
				t.Fatalf("field %d ascending %v want %v; descending %v want %v", field, ids(asc[i].Items), ids(want), ids(desc[i].Items), ids(descWant))
			}
		}
	})
}
