package youtube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestSearchRowsOpenWhatTheyName(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n, rows := rapid.IntRange(0, 4).Draw(t, "rows"), []string{}
		wantKind, wantID, wantSubtitle, wantArtist := map[string]TargetKind{}, map[string]string{}, map[string]string{}, map[string]string{}
		for i := range n {
			title, kind, suffix := fmt.Sprintf("Item %d", i), rapid.SampledFrom([]string{"album", "playlist", "podcast", "track"}).Draw(t, "kind"), rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "suffix")
			artistName, artistID, year, tracks := "Artist"+suffix, "UC"+suffix, rapid.IntRange(1900, 2025).Draw(t, "year"), rapid.IntRange(1, 50).Draw(t, "tracks")
			switch kind {
			case "album":
				rows = append(rows, fmt.Sprintf(`{"musicResponsiveListItemRenderer":{"navigationEndpoint":{"browseEndpoint":{"browseId":%q}},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":%q}]}}},{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Album"},{"text":" • "},{"text":%q,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}},{"text":" • "},{"text":"%d"}]}}}]}}`, "MPR"+suffix, title, artistName, artistID, year))
				wantKind[title], wantID[title], wantSubtitle[title] = TargetAlbum, "MPR"+suffix, fmt.Sprintf("%s • %d", artistName, year)
			case "playlist":
				rows = append(rows, fmt.Sprintf(`{"musicResponsiveListItemRenderer":{"navigationEndpoint":{"browseEndpoint":{"browseId":%q}},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":%q}]}}},{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Playlist"},{"text":" • "},{"text":%q,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}},{"text":" • "},{"text":"%d tracks"}]}}}]}}`, "VLPL"+suffix, title, artistName, artistID, tracks))
				wantKind[title], wantID[title], wantSubtitle[title] = TargetPlaylist, "VLPL"+suffix, fmt.Sprintf("%s • %d tracks", artistName, tracks)
			case "podcast":
				rows = append(rows, fmt.Sprintf(`{"musicResponsiveListItemRenderer":{"navigationEndpoint":{"browseEndpoint":{"browseId":%q}},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":%q}]}}},{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Podcast"},{"text":" • "},{"text":%q,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}}]}}}]}}`, "MPSPP"+suffix, title, artistName, artistID))
				wantKind[title], wantID[title], wantSubtitle[title] = TargetPodcast, "MPSPP"+suffix, artistName
			case "track":
				video := "vid" + suffix
				rows = append(rows, fmt.Sprintf(`{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":%q},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":%q}]}}},{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Song"},{"text":" • "},{"text":%q,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}},{"text":" • "},{"text":"3:42"}]}}}]}}`, video, title, artistName, artistID))
				wantKind[title], wantID[title], wantSubtitle[title], wantArtist[title] = TargetTrack, video, artistName, artistID
			}
		}
		page := fmt.Sprintf(`{"contents":{"tabbedSearchResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[%s]}}}}]}}}`, strings.Join(rows, ","))
		result := NewClient(Options{}).newSearchResult([]byte(page))
		if len(result.Items) != n {
			t.Fatalf("got %d items, want %d: %+v", len(result.Items), n, result.Items)
		}
		for _, item := range result.Items {
			target := item.Target()
			if target.Kind != wantKind[item.Title] || target.ID != wantID[item.Title] || item.Subtitle != wantSubtitle[item.Title] || item.ArtistID() != wantArtist[item.Title] {
				t.Fatalf("%q: target %d %q subtitle %q artist %q, want %d %q %q %q", item.Title, target.Kind, target.ID, item.Subtitle, item.ArtistID(), wantKind[item.Title], wantID[item.Title], wantSubtitle[item.Title], wantArtist[item.Title])
			}
		}
	})
}

func TestSearchTopResultCard(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		kind := rapid.SampledFrom([]string{"artist", "song"}).Draw(t, "kind")
		suffix := rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "suffix")
		title, artistID, video := "Name"+suffix, "UC"+suffix, "vid"+suffix
		var body, wantSubtitle, wantID string
		var wantKind TargetKind
		wantVideo, wantDuration, wantItems := "", "", 0
		switch kind {
		case "artist":
			body = fmt.Sprintf(`{"contents":{"musicCardShelfRenderer":{"title":{"runs":[{"text":%q,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}}]},"subtitle":{"runs":[{"text":"Artist"},{"text":" • "},{"text":"12M monthly audience"}]},"contents":[{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":%q},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Card Song"}]}}}]}}]}}}`, title, artistID, "card"+suffix)
			wantSubtitle, wantID, wantKind, wantItems = "Artist • 12M monthly audience", artistID, TargetArtist, 1
		default:
			body = fmt.Sprintf(`{"contents":{"musicCardShelfRenderer":{"title":{"runs":[{"text":%q,"navigationEndpoint":{"watchEndpoint":{"videoId":%q}}}]},"subtitle":{"runs":[{"text":"Video"},{"text":" • "},{"text":"Radiohead"},{"text":" • "},{"text":"3:57"}]}}}}`, title, video)
			wantSubtitle, wantID, wantKind, wantVideo, wantDuration = "Video • Radiohead", video, TargetTrack, video, "3:57"
		}
		result := NewClient(Options{}).newSearchResult([]byte(body))
		top := result.TopResult
		target := top.Target()
		if top.Title != title || top.Subtitle != wantSubtitle || target.Kind != wantKind || target.ID != wantID || top.VideoID != wantVideo || top.Duration != wantDuration || top.IsVideo() != (kind == "song") || len(result.Items) != wantItems || (kind == "artist" && (result.Items[0].Title != "Card Song" || result.Items[0].VideoID != "card"+suffix)) {
			t.Fatalf("%s card = %+v target %+v items %+v", kind, top, target, result.Items)
		}
	})
}

func TestPodcastShowListsItsEpisodes(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		suffix := rapid.StringMatching(`[A-Za-z0-9]{1,6}`).Draw(t, "suffix")
		showTitle, smallThumb, showThumb, description := "Show "+suffix, "https://img.test/small-"+suffix, "https://img.test/show-"+suffix, "Quiet music,\n\nquietly "+suffix
		showToken, moreToken, moreVideo := "more-"+suffix, "next-"+suffix, "more"+suffix
		var episodes, wantEpisodes []string
		for i := range rapid.IntRange(1, 3).Draw(t, "episodes") {
			title, video, progress, views, minutes := fmt.Sprintf("Episode %d %s", i+1, suffix), fmt.Sprintf("ep%d%s", i+1, suffix), rapid.IntRange(0, 100).Draw(t, "progress"), rapid.IntRange(1, 9999).Draw(t, "views"), rapid.IntRange(1, 180).Draw(t, "minutes")
			episodeDesc := fmt.Sprintf("Note %s,\n\nline two", title)
			episodes = append(episodes, fmt.Sprintf(`{"musicMultiRowListItemRenderer":{"title":{"runs":[{"text":%q,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}}]},"subtitle":{"runs":[{"text":%q}]},"description":{"runs":[{"text":%q}]},"onTap":{"watchEndpoint":{"videoId":%q,"watchEndpointMusicSupportedConfigs":{"watchEndpointMusicConfig":{"musicVideoType":"MUSIC_VIDEO_TYPE_PODCAST_EPISODE"}}}},"playbackProgress":{"musicPlaybackProgressRenderer":{"playbackProgressPercentage":%d,"durationText":{"runs":[{"text":" • "},{"text":%q}]}}}}}`, title, "MPED"+video, fmt.Sprintf("%d views • May %d", views, i+1), episodeDesc, video, progress, fmt.Sprintf("%d min", minutes)))
			wantEpisodes = append(wantEpisodes, fmt.Sprintf("%s|%s|%d views • May %d • %d min|Note %s, line two|%d|true", video, title, views, i+1, minutes, title, progress))
		}
		showBody := fmt.Sprintf(`{"contents":{"twoColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[{"musicResponsiveHeaderRenderer":{"title":{"runs":[{"text":%q}]},"description":{"musicDescriptionShelfRenderer":{"description":{"runs":[{"text":%q}]}}},"thumbnail":{"musicThumbnailRenderer":{"thumbnail":{"thumbnails":[{"url":%q},{"url":%q}]}}}}}]}}}}],"secondaryContents":{"sectionListRenderer":{"contents":[{"musicShelfRenderer":{"contents":[%s],"continuations":[{"nextContinuationData":{"continuation":%q}}]}}]}}}}}`, showTitle, description, smallThumb, showThumb, strings.Join(episodes, ","), showToken)
		moreBody := fmt.Sprintf(`{"continuationContents":{"musicShelfContinuation":{"contents":[{"musicMultiRowListItemRenderer":{"title":{"runs":[{"text":"More Episode"}]},"onTap":{"watchEndpoint":{"videoId":%q,"watchEndpointMusicSupportedConfigs":{"watchEndpointMusicConfig":{"musicVideoType":"MUSIC_VIDEO_TYPE_PODCAST_EPISODE"}}}}}}],"continuations":[{"nextContinuationData":{"continuation":%q}}]}}}`, moreVideo, moreToken)
		var calls int
		client := NewClient(Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			body := map[int]string{1: showBody, 2: moreBody}[calls]
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		show, err := client.GetPodcast(context.Background(), "MPSPP"+suffix)
		if err != nil || show.Title != showTitle || show.Thumbnail != showThumb || show.Description != "Quiet music, quietly "+suffix || show.ContinuationToken != showToken || len(show.Items) != len(wantEpisodes) {
			t.Fatalf("err=%v show = %+v, want %q %q %q %q", err, show, showTitle, showThumb, "Quiet music, quietly "+suffix, showToken)
		}
		var gotEpisodes []string
		for _, item := range show.Items {
			gotEpisodes = append(gotEpisodes, fmt.Sprintf("%s|%s|%s|%s|%d|%t", item.VideoID, item.Title, item.Subtitle, item.Description, item.ProgressPercent, item.Target().Kind == TargetTrack && item.IsEpisode()))
		}
		if strings.Join(gotEpisodes, "\n") != strings.Join(wantEpisodes, "\n") {
			t.Fatalf("episodes = %q, want %q", gotEpisodes, wantEpisodes)
		}
		more, err := client.ContinuePodcast(context.Background(), show.ContinuationToken)
		if err != nil || len(more.Items) != 1 || more.Items[0].VideoID != moreVideo || more.ContinuationToken != moreToken {
			t.Fatalf("err=%v more = %+v, continuation %q", err, more, more.ContinuationToken)
		}
		if _, err := client.GetPodcast(context.Background(), "VLPL"+suffix); err == nil {
			t.Fatal("a playlist ID was read as a show")
		}
	})
}

func TestLoudnessUsesTheSignedInWebPlayer(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		auth, _ := NewCookieAuth("SAPISID=test", CookieOptions{})
		video := "vid-" + rapid.StringMatching(`[A-Za-z0-9]{1,6}`).Draw(t, "suffix")
		loud := rapid.OneOf(rapid.IntRange(1, 30), rapid.IntRange(-30, -1)).Draw(t, "loud")
		path, payload := "", map[string]any{}
		client := NewClient(Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			path = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&payload)
			body := fmt.Sprintf(`{"playabilityStatus":{"status":"OK"},"playerConfig":{"audioConfig":{"loudnessDb":%d}}}`, loud)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		got, err := client.Loudness(context.Background(), video)
		clientInfo, _ := payload["context"].(map[string]any)["client"].(map[string]any)
		if err != nil || got.LoudnessDB != float64(loud) || path != "/youtubei/v1/player" || payload["videoId"] != video || clientInfo["clientName"] != "WEB" {
			t.Fatalf("loudness = %+v, %v; path %q payload %#v", got, err, path, payload)
		}
	})
}

func TestUpNextTellsSongsFromVideos(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n, items, want := rapid.IntRange(0, 4).Draw(t, "items"), []string{}, map[string]bool{}
		for i := range n {
			id := fmt.Sprintf("v%d", i)
			videoType := rapid.SampledFrom([]string{"MUSIC_VIDEO_TYPE_ATV", "MUSIC_VIDEO_TYPE_OMV", ""}).Draw(t, "type")
			items = append(items, fmt.Sprintf(`{"playlistPanelVideoRenderer":{"videoId":%q,"title":{"runs":[{"text":"T%d"}]},"navigationEndpoint":{"watchEndpoint":{"watchEndpointMusicSupportedConfigs":{"watchEndpointMusicConfig":{"musicVideoType":%q}}}}}}`, id, i, videoType))
			want[id] = videoType == "MUSIC_VIDEO_TYPE_OMV"
		}
		got := upNextResult(decodeResponse([]byte(fmt.Sprintf(`{"contents":{"playlistPanelRenderer":{"contents":[%s]}}}`, strings.Join(items, ",")))))
		if len(got.Items) != n {
			t.Fatalf("got %d items, want %d", len(got.Items), n)
		}
		for _, item := range got.Items {
			if item.IsVideo() != want[item.VideoID] {
				t.Fatalf("%s: video=%t, want %t", item.VideoID, item.IsVideo(), want[item.VideoID])
			}
		}
	})
}
