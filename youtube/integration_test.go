package youtube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestBrowseHeadingUsesThePagesOwnCover(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		shape := rapid.SampledFrom([]string{"nested", "header", "empty"}).Draw(t, "shape")
		suffix := rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "suffix")
		title := rapid.StringMatching(`[A-Za-z0-9 ]{0,8}`).Draw(t, "title")
		coverURL, smallURL, portraitURL, relatedURL, trackURL := "https://img.test/cover"+suffix, "https://img.test/small"+suffix, "https://img.test/portrait"+suffix, "https://img.test/related"+suffix, "https://img.test/track"+suffix
		includeHeader, includeTitle, includeCover, hasPortrait := rapid.Bool().Draw(t, "header"), rapid.Bool().Draw(t, "title"), rapid.Bool().Draw(t, "cover"), rapid.Bool().Draw(t, "portrait")
		titleField, coverField, portraitField := "", "", ""
		if includeTitle {
			titleField = fmt.Sprintf(`,"title":{"runs":[{"text":%q}]}`, title)
		}
		if includeCover {
			coverField = fmt.Sprintf(`,"thumbnail":{"musicThumbnailRenderer":{"thumbnail":{"thumbnails":[{"url":%q},{"url":%q}]}}}`, smallURL, coverURL)
		}
		if hasPortrait {
			portraitField = fmt.Sprintf(`,"straplineThumbnail":{"musicThumbnailRenderer":{"thumbnail":{"thumbnails":[{"url":%q}]}}}`, portraitURL)
		}
		fields := strings.TrimPrefix(titleField+coverField+portraitField, ",")
		header := ""
		if includeHeader {
			header = fmt.Sprintf(`{"musicResponsiveHeaderRenderer":{%s}}`, fields)
		}
		key := rapid.SampledFrom([]string{"musicDetailHeaderRenderer", "musicImmersiveHeaderRenderer", "musicResponsiveHeaderRenderer"}).Draw(t, "renderer")
		nested := fmt.Sprintf(`{"contents":{"twoColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[%s]}}}}],"secondaryContents":{"sectionListRenderer":{"contents":[{"musicShelfRenderer":{"contents":[{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":%q},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Album track"}]}}}],"thumbnail":{"thumbnails":[{"url":%q}]}}}]}},{"musicResponsiveHeaderRenderer":{"title":{"runs":[{"text":"Related"}]},"thumbnail":{"thumbnails":[{"url":%q}]}}}]}}}}}`, header, "track"+suffix, trackURL, relatedURL)
		body := map[string]string{"nested": nested, "header": fmt.Sprintf(`{"header":{%q:{%s}}}`, key, fields), "empty": `{}`}[shape]
		got := browseResult(decodeResponse([]byte(body)))
		wantTitle := ""
		if includeTitle && title != "" && ((shape == "nested" && includeHeader) || shape == "header") {
			wantTitle = title
		}
		wantThumb := ""
		if includeCover && wantTitle != "" {
			wantThumb = coverURL
		}
		wantItems := 0
		if shape == "nested" {
			wantItems = 1
		}
		if got.Title != wantTitle || got.Thumbnail != wantThumb || len(got.Items) != wantItems {
			t.Fatalf("shape=%s title=%q header=%t/%t/%t: got %q %q %d items, want %q %q", shape, title, includeHeader, includeTitle, includeCover, got.Title, got.Thumbnail, len(got.Items), wantTitle, wantThumb)
		}
	})
}

func TestGetHistoryReadsShelvesAndPlays(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		suffix := rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "suffix")
		var shelves, wantTitles, want []string
		for s := range rapid.IntRange(1, 3).Draw(t, "sections") {
			sectionTitle := fmt.Sprintf("Shelf %d %s", s, suffix)
			want = append(want, fmt.Sprintf("%d|section|%s", s, sectionTitle))
			var rows []string
			for i := range rapid.IntRange(0, 3).Draw(t, "plays") {
				video, title := fmt.Sprintf("v%d_%d%s", s, i, suffix), fmt.Sprintf("Song %d %d", s, i)
				artist, album := fmt.Sprintf("Artist %d", i), fmt.Sprintf("Album %d", s)
				duration := fmt.Sprintf("%d:%02d", rapid.IntRange(0, 9).Draw(t, "minutes"), rapid.IntRange(0, 59).Draw(t, "seconds"))
				thumb := "https://img.test/" + video
				rows = append(rows, fmt.Sprintf(`{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":%q},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":%q}]}}},{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":%q},{"text":" • "},{"text":%q}]}}}],"thumbnail":{"thumbnails":[{"url":%q}]},"fixedColumns":[{"musicResponsiveListItemFixedColumnRenderer":{"text":{"runs":[{"text":%q}]}}}]}}`, video, title, artist, album, thumb, duration))
				want = append(want, fmt.Sprintf("%d|%s|%s|%s|%s|%s", s, video, title, artist+" • "+album, duration, thumb))
			}
			shelves = append(shelves, fmt.Sprintf(`{"musicShelfRenderer":{"title":{"runs":[{"text":%q}]},"contents":[%s]}}`, sectionTitle, strings.Join(rows, ",")))
			wantTitles = append(wantTitles, sectionTitle)
		}
		body := fmt.Sprintf(`{"contents":{"singleColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[%s]}}}}]}}}`, strings.Join(shelves, ","))
		var asked string
		client := NewClient(Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			data, _ := io.ReadAll(r.Body)
			asked = string(data)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		result, err := client.GetHistory(context.Background())
		if err != nil || !strings.Contains(asked, `"browseId":"FEmusic_history"`) || len(result.Sections) != len(wantTitles) {
			t.Fatalf("err=%v asked=%s sections=%+v", err, asked, result)
		}
		var got []string
		for s, section := range result.Sections {
			got = append(got, fmt.Sprintf("%d|section|%s", s, section.Title))
			for _, item := range section.Items {
				got = append(got, fmt.Sprintf("%d|%s|%s|%s|%s|%s", s, item.VideoID, item.Title, item.Subtitle, item.Duration, item.Thumbnail))
			}
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("plays = %q, want %q", got, want)
		}
	})
}

func TestContinueBrowseReusesIssuedVisitorData(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		suffix := rapid.StringMatching(`[A-Za-z0-9]{1,6}`).Draw(t, "suffix")
		visitorData, token, sectionTitle, itemTitle, video := "visitor-"+suffix, "cont-"+suffix, "More "+suffix, "More Ambient "+suffix, "vid"+suffix
		var headers, paths, reqBody []string
		bodies := [2]string{fmt.Sprintf(`{"responseContext":{"visitorData":%q},"contents":{"sectionListRenderer":{"contents":[]}}}`, visitorData), fmt.Sprintf(`{"continuationContents":{"sectionListContinuation":{"contents":[{"musicCarouselShelfRenderer":{"header":{"musicCarouselShelfBasicHeaderRenderer":{"title":{"runs":[{"text":%q}]}}},"contents":[{"musicTwoRowItemRenderer":{"title":{"runs":[{"text":%q}]},"subtitle":{"runs":[{"text":"Someone"}]},"navigationEndpoint":{"watchEndpoint":{"videoId":%q}}}}]}}]}}}`, sectionTitle, itemTitle, video)}
		client := NewClient(Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			headers, paths = append(headers, r.Header.Get("X-Goog-Visitor-Id")), append(paths, r.URL.Path)
			data, _ := io.ReadAll(r.Body)
			reqBody = append(reqBody, string(data))
			body := bodies[len(reqBody)-1]
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		_, homeErr := client.GetHomeFeed(context.Background())
		result, err := client.ContinueBrowse(context.Background(), token)
		if homeErr != nil || err != nil || len(paths) != 2 || len(reqBody) != 2 || paths[0] != "/youtubei/v1/browse" || paths[1] != "/youtubei/v1/browse" || headers[0] != "" || headers[1] != visitorData || !strings.Contains(reqBody[1], fmt.Sprintf(`"visitorData":%q`, visitorData)) || !strings.Contains(reqBody[1], fmt.Sprintf(`"continuation":%q`, token)) || !strings.Contains(reqBody[1], `"clientName":"WEB_REMIX"`) {
			t.Fatalf("err=%v/%v paths=%q headers=%q body=%q", homeErr, err, paths, headers, reqBody)
		}
		if len(result.Sections) != 1 || result.Sections[0].Title != sectionTitle || len(result.Sections[0].Items) != 1 || result.Sections[0].Items[0].Title != itemTitle || result.Sections[0].Items[0].VideoID != video {
			t.Fatalf("result = %+v, want section %q item %q %q", result, sectionTitle, itemTitle, video)
		}
	})
}

func TestBrowseReadsTheTokenYouTubeAppendsWithItsItems(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		suffix := rapid.StringMatching(`[A-Za-z0-9]{1,6}`).Draw(t, "suffix")
		video, title, token := "v"+suffix, "Track "+suffix, "more-"+suffix
		page := fmt.Sprintf(`{"onResponseReceivedActions":[{"appendContinuationItemsAction":{"continuationItems":[{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":%q},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":%q}]}}}]}},{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":%q,"request":"CONTINUATION_REQUEST_TYPE_BROWSE"}}}}]}}]}`, video, title, token)
		result := browseResult(decodeResponse([]byte(page)))
		if result.ContinuationToken != token || len(result.Sections) != 0 || len(result.Items) != 1 || result.Items[0].VideoID != video || result.Items[0].Title != title {
			t.Fatalf("result = %+v, want token %q item %q %q", result, token, video, title)
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestUnreachableIsToldFromABadAnswer(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		status, body := rapid.IntRange(400, 599).Draw(t, "status"), rapid.SampledFrom([]string{"boom", "<html>error</html>", ""}).Draw(t, "body")
		client := NewClient(Options{APIKey: "k", HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		if _, err := client.GetHomeFeed(context.Background()); err == nil || errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", status)) {
			t.Fatalf("HTTP %d: err = %v", status, err)
		}
		failing := NewClient(Options{APIKey: "k", HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("connection refused")
		})}})
		if _, err := failing.GetHomeFeed(context.Background()); !errors.Is(err, ErrUnreachable) {
			t.Fatalf("server gone: err = %v, want ErrUnreachable", err)
		}
	})
}
