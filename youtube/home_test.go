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
