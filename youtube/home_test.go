package youtube

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestHomeFeedLeadsWithQuickPicks(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		// Each page is a list of shelf titles; Quick picks, under
		// either of its names, is on at most one.
		pages := make([][]string, rapid.IntRange(1, 7).Draw(t, "pages"))
		for i := range pages {
			for j := range rapid.IntRange(1, 3).Draw(t, "shelves") {
				pages[i] = append(pages[i], fmt.Sprintf("Shelf %d-%d", i, j))
			}
		}
		name := rapid.SampledFrom([]string{"Quick picks", "Song mixes"}).Draw(t, "name")
		at := rapid.IntRange(-1, len(pages)-1).Draw(t, "quick picks page")
		if at >= 0 {
			pages[at] = slices.Insert(pages[at], rapid.IntRange(0, len(pages[at])).Draw(t, "place"), name)
		}
		fails := rapid.IntRange(1, 8).Draw(t, "failing page")

		asked := 0
		client := NewClient(Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			page := 0
			for i := range pages {
				if strings.Contains(string(body), fmt.Sprintf(`"continuation":"page-%d"`, i)) {
					page = i
				}
			}
			asked++
			status, reply := http.StatusOK, homePage(pages, page)
			if page == fails {
				status, reply = http.StatusBadRequest, `{}`
			}
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
		})}})

		got, err := client.GetHomeFeed(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		// The pages in the feed: up to the one with Quick picks, four past the
		// first at most, and none from the failing one on.
		last := min(len(pages)-1, 4, fails-1)
		if at >= 0 {
			last = min(last, at)
		}
		want := slices.Concat(pages[:last+1]...)
		if i := slices.Index(want, name); i >= 0 {
			want = slices.Insert(slices.Delete(want, i, i+1), 0, name)
		}
		wantToken := ""
		if last+1 < len(pages) {
			wantToken = fmt.Sprintf("page-%d", last+1)
		}
		var titles []string
		for _, section := range got.Sections {
			titles = append(titles, section.Title)
		}
		if !slices.Equal(titles, want) || got.ContinuationToken != wantToken || asked > last+2 {
			t.Fatalf("shelves %q token %q after %d requests, want %q %q", titles, got.ContinuationToken, asked, want, wantToken)
		}
	})
}

func homePage(pages [][]string, page int) string {
	var shelves []string
	for _, title := range pages[page] {
		shelves = append(shelves, fmt.Sprintf(`{"musicCarouselShelfRenderer":{"header":{"musicCarouselShelfBasicHeaderRenderer":{"title":{"runs":[{"text":%q}]}}},"contents":[{"musicTwoRowItemRenderer":{"title":{"runs":[{"text":%q}]},"navigationEndpoint":{"watchEndpoint":{"videoId":%q}}}}]}}`, title, "Song of "+title, title))
	}
	next := ""
	if page+1 < len(pages) {
		next = fmt.Sprintf(`,"continuations":[{"nextContinuationData":{"continuation":"page-%d"}}]`, page+1)
	}
	key, list := "contents", "sectionListRenderer"
	if page > 0 {
		key, list = "continuationContents", "sectionListContinuation"
	}
	return fmt.Sprintf(`{%q:{%q:{"contents":[%s]%s}}}`, key, list, strings.Join(shelves, ","), next)
}

func TestHomeFeedKeepsSpeedDialFirst(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		pages := make([][]string, rapid.IntRange(1, 7).Draw(t, "pages"))
		for i := range pages {
			for j := range rapid.IntRange(1, 3).Draw(t, "shelves") {
				pages[i] = append(pages[i], fmt.Sprintf("Shelf %d-%d", i, j))
			}
		}
		name := rapid.SampledFrom([]string{"Quick picks", "Song mixes"}).Draw(t, "name")
		at := rapid.IntRange(-1, len(pages)-1).Draw(t, "quick picks page")
		if at >= 0 {
			pages[at] = slices.Insert(pages[at], rapid.IntRange(0, len(pages[at])).Draw(t, "place"), name)
		}
		dialItems := rapid.IntRange(1, 6).Draw(t, "dial items")

		client := NewClient(Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			page := 0
			for i := range pages {
				if strings.Contains(string(body), fmt.Sprintf(`"continuation":"page-%d"`, i)) {
					page = i
				}
			}
			reply := homePage(pages, page)
			if page == 0 {
				var tiles []string
				for i := range dialItems {
					tiles = append(tiles, lockupJSON(fmt.Sprintf("Tile %d", i), fmt.Sprintf("vid-%d", i), "", "MUSIC_VIDEO_TYPE_ATV", "", false, []string{"https://img.test/s=w60", fmt.Sprintf("https://img.test/l%d=w544", i)}))
				}
				dial := fmt.Sprintf(`{"musicGridCarouselShelfViewModel":{"header":{"sectionHeaderViewModel":{"headline":{"content":"Speed dial"}}},"contents":[%s]}},`, strings.Join(tiles, ","))
				reply = strings.Replace(reply, `"contents":[`, `"contents":[`+dial, 1)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
		})}})

		got, err := client.GetHomeFeed(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		last := min(len(pages)-1, 4)
		if at >= 0 {
			last = min(last, at)
		}
		want := append([]string{"Speed dial"}, slices.Concat(pages[:last+1]...)...)
		if i := slices.Index(want, name); i >= 0 {
			want = slices.Insert(slices.Delete(want, i, i+1), 1, name)
		}
		var titles []string
		for _, section := range got.Sections {
			titles = append(titles, section.Title)
		}
		if !slices.Equal(titles, want) {
			t.Fatalf("shelves %q, want %q", titles, want)
		}
		if got.Sections[0].Kind != SpeedDialKind || len(got.Sections[0].Items) != dialItems {
			t.Fatalf("first section kind=%q items=%d, want %q %d", got.Sections[0].Kind, len(got.Sections[0].Items), SpeedDialKind, dialItems)
		}
	})
}

func TestSpeedDialLockupParsing(t *testing.T) {
	type spec struct {
		title      string
		videoID    string
		browseID   string
		videoType  string
		pageType   string
		attachment bool
		thumbs     []string
		wantKeep   bool
		wantKind   ItemKind
		wantTarget TargetKind
		wantID     string
	}
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 12).Draw(t, "tiles")
		specs := make([]spec, n)
		var tiles []string
		for i := range specs {
			variant := rapid.SampledFrom([]string{"atv", "untyped", "ugc", "episode", "playlist", "artist", "album", "no-title", "no-id"}).Draw(t, "variant")
			title := fmt.Sprintf("Item %d", i)
			s := spec{title: title, wantKeep: true}
			switch variant {
			case "atv":
				s.videoID, s.videoType = fmt.Sprintf("v-%d", i), "MUSIC_VIDEO_TYPE_ATV"
				s.wantKind, s.wantTarget, s.wantID = KindTrack, TargetTrack, s.videoID
			case "untyped":
				s.videoID = fmt.Sprintf("u-%d", i)
				s.wantKind, s.wantTarget, s.wantID = KindTrack, TargetTrack, s.videoID
			case "ugc":
				s.videoID, s.videoType = fmt.Sprintf("g-%d", i), "MUSIC_VIDEO_TYPE_UGC"
				s.wantKind, s.wantTarget, s.wantID = KindVideo, TargetTrack, s.videoID
			case "episode":
				s.videoID, s.videoType = fmt.Sprintf("e-%d", i), "MUSIC_VIDEO_TYPE_PODCAST_EPISODE"
				s.wantKind, s.wantTarget, s.wantID = KindEpisode, TargetTrack, s.videoID
			case "playlist":
				s.browseID, s.pageType, s.attachment = fmt.Sprintf("VLPL%d", i), "MUSIC_PAGE_TYPE_PLAYLIST", true
				s.wantKind, s.wantTarget, s.wantID = KindPlaylist, TargetPlaylist, s.browseID
			case "artist":
				s.browseID, s.pageType = fmt.Sprintf("UC%d", i), "MUSIC_PAGE_TYPE_ARTIST"
				s.wantKind, s.wantTarget, s.wantID = KindArtist, TargetArtist, s.browseID
			case "album":
				s.browseID, s.pageType = fmt.Sprintf("MPREb_%d", i), "MUSIC_PAGE_TYPE_ALBUM"
				s.wantKind, s.wantTarget, s.wantID = KindAlbum, TargetAlbum, s.browseID
			case "no-title":
				s.title, s.videoID, s.wantKeep = "", fmt.Sprintf("nt-%d", i), false
			case "no-id":
				s.wantKeep = false
			}
			thumbCount := rapid.IntRange(0, 3).Draw(t, "thumbs")
			for j := range thumbCount {
				s.thumbs = append(s.thumbs, fmt.Sprintf("https://img.test/%d-%d", i, j))
			}
			specs[i] = s
			tiles = append(tiles, lockupJSON(s.title, s.videoID, s.browseID, s.videoType, s.pageType, s.attachment, s.thumbs))
		}
		raw := fmt.Sprintf(`{"contents":{"sectionListRenderer":{"contents":[{"musicGridCarouselShelfViewModel":{"header":{"sectionHeaderViewModel":{"headline":{"content":"Speed dial"}}},"contents":[%s]}}]}}}`, strings.Join(tiles, ","))
		got := browseResult(decodeResponse([]byte(raw)))
		if len(got.Sections) != 1 || got.Sections[0].Title != "Speed dial" || got.Sections[0].Kind != SpeedDialKind {
			t.Fatalf("unexpected sections: %+v", got.Sections)
		}
		var want []spec
		for _, s := range specs {
			if s.wantKeep {
				want = append(want, s)
			}
		}
		items := got.Sections[0].Items
		if len(items) != len(want) {
			t.Fatalf("got %d items, want %d", len(items), len(want))
		}
		for i, w := range want {
			item := items[i]
			wantThumb := ""
			if len(w.thumbs) > 0 {
				wantThumb = w.thumbs[len(w.thumbs)-1]
			}
			target := item.Target()
			if item.Title != w.title || item.Kind != w.wantKind || item.ID != w.wantID || item.Thumbnail != wantThumb || target.Kind != w.wantTarget || target.ID != w.wantID {
				t.Fatalf("item %d = %+v (target %+v), want title=%q kind=%q id=%q thumb=%q target=%v", i, item, target, w.title, w.wantKind, w.wantID, wantThumb, w.wantTarget)
			}
		}
	})
}

func lockupJSON(title, videoID, browseID, videoType, pageType string, attachment bool, thumbs []string) string {
	titleObj := fmt.Sprintf(`{"content":%q}`, title)
	if attachment {
		titleObj = fmt.Sprintf(`{"content":%q,"attachmentRuns":[{"startIndex":%d,"length":0}]}`, title, len(title))
	}
	var sources []string
	for _, u := range thumbs {
		sources = append(sources, fmt.Sprintf(`{"url":%q}`, u))
	}
	tap := `{}`
	switch {
	case videoID != "":
		cfg := ""
		if videoType != "" {
			cfg = fmt.Sprintf(`,"watchEndpointMusicSupportedConfigs":{"watchEndpointMusicConfig":{"musicVideoType":%q}}`, videoType)
		}
		tap = fmt.Sprintf(`{"watchEndpoint":{"videoId":%q%s}}`, videoID, cfg)
	case browseID != "":
		cfg := ""
		if pageType != "" {
			cfg = fmt.Sprintf(`,"browseEndpointContextSupportedConfigs":{"browseEndpointContextMusicConfig":{"pageType":%q}}`, pageType)
		}
		tap = fmt.Sprintf(`{"browseEndpoint":{"browseId":%q%s}}`, browseID, cfg)
	}
	// Include a menu referencing another album/artist to prove parseLockup uses onTap only.
	menu := `{"buttonViewModel":{"onTap":{"innertubeCommand":{"openPopupAction":{"popup":{"menuPopupRenderer":{"items":[{"menuNavigationItemRenderer":{"navigationEndpoint":{"browseEndpoint":{"browseId":"UCmenu_artist"}}}}]}}}}}}}`
	return fmt.Sprintf(`{"lockupViewModel":{"contentImage":{"thumbnailViewModel":{"image":{"sources":[%s]}}},"metadata":{"lockupMetadataViewModel":{"title":%s,"menuButton":%s}},"rendererContext":{"commandContext":{"onTap":{"innertubeCommand":%s}}}}}`, strings.Join(sources, ","), titleObj, menu, tap)
}
