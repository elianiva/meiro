package youtube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func TestRetryAfterIsNeverNegative(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		now, seconds := time.Unix(1_700_000_000, 0), rapid.IntRange(1, 1<<20).Draw(t, "seconds")
		kind := rapid.SampledFrom([]string{"seconds", "date", "fallback"}).Draw(t, "kind")
		var value string
		want := time.Minute
		switch kind {
		case "seconds":
			value, want = strconv.Itoa(seconds), time.Duration(seconds)*time.Second
		case "date":
			value, want = now.Add(time.Duration(seconds)*time.Second).UTC().Format(http.TimeFormat), time.Duration(seconds)*time.Second
		default:
			value = rapid.SampledFrom([]string{"0", "-1", "", "x", "1.5", "999999999999999999999999999999", now.Add(-time.Second).UTC().Format(http.TimeFormat)}).Draw(t, "fallback")
		}
		got := retryAfter(value, now)
		if got != want || got < 0 {
			t.Fatalf("retryAfter(%q, %v) = %v, want %v", value, now, got, want)
		}
	})
}

func TestPrivateReadsAreNotRefusedWrites(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		auth, _ := NewCookieAuth("SAPISID=test", CookieOptions{})
		endpoint, body := rapid.SampledFrom([]string{"browse", "continuation", "next", "playlist/create", "like/like", "subscription/subscribe"}).Draw(t, "endpoint"), rapid.SampledFrom([]string{`{"error":{"code":400}}`, `{"actions":[{"showEngagementPanelEndpoint":{}}]}`, `{}`}).Draw(t, "body")
		client := NewClient(Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		_, err := client.execute(PrivateRequest(context.Background()), endpoint, map[string]any{})
		read := endpoint == "browse" || endpoint == "continuation" || endpoint == "next"
		if want := !read && body != `{}`; errors.Is(err, ErrCollectionWriteRefused) != want {
			t.Fatalf("%s with %s: err %v, want refused=%t", endpoint, body, err, want)
		}
	})
}

func TestPrivatePlaylistOwnerAndTitleReadTheTabHeader(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		videoID := "v" + rapid.StringMatching(`[A-Za-z0-9]{1,6}`).Draw(t, "suffix")
		editID := rapid.SampledFrom([]string{"PLmine", "VLPLmine", "PLother", ""}).Draw(t, "edit")
		privacy := rapid.SampledFrom([]string{"PRIVATE", "UNLISTED", ""}).Draw(t, "privacy")
		deleteID := rapid.SampledFrom([]string{"PLmine", "VLPLmine", "PLother", ""}).Draw(t, "delete")
		requested := rapid.SampledFrom([]string{"PLmine", "PLother", ""}).Draw(t, "requested")
		includeDelete := rapid.Bool().Draw(t, "includeDelete")
		deleteCommand := ""
		if includeDelete {
			deleteCommand = fmt.Sprintf(`{"menuNavigationItemRenderer":{"icon":{"iconType":"DELETE"},"navigationEndpoint":{"confirmDialogEndpoint":{"content":{"confirmDialogRenderer":{"confirmButton":{"buttonRenderer":{"serviceEndpoint":{"deletePlaylistEndpoint":{"playlistId":%q}}}}}}}}}}`, deleteID)
		}
		page := fmt.Sprintf(`{"contents":{"twoColumnBrowseResultsRenderer":{"secondaryContents":{"sectionListRenderer":{"contents":[{"musicPlaylistShelfRenderer":{"contents":[{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":%q},"menu":{"menuRenderer":{"items":[{"menuServiceItemRenderer":{"serviceEndpoint":{"deletePlaylistEndpoint":{"playlistId":"PLmine"}}}}]}}}}]}}]}},"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[{"musicEditablePlaylistDetailHeaderRenderer":{"editHeader":{"musicPlaylistEditHeaderRenderer":{"playlistId":%q,"privacy":%q}},"header":{"musicResponsiveHeaderRenderer":{"title":{"runs":[{"text":"Mine"}]},"buttons":[{"menuRenderer":{"items":[%s]}}]}}}}]}}}}]}}}`, videoID, editID, privacy, deleteCommand)
		root := decodeResponse([]byte(page))
		wantOwner := includeDelete && requested != "" && privacy == "PRIVATE" && strings.TrimPrefix(editID, "VL") == requested && strings.TrimPrefix(deleteID, "VL") == requested
		track := collectionTrackPage(root, false, false)
		if got := privatePlaylistOwner(root, requested); got != wantOwner || track.Title != "Mine" || len(track.Items) != 1 || track.Items[0].VideoID != videoID {
			t.Fatalf("owner = %t want %t, page = %+v", got, wantOwner, track)
		}
	})
}

func TestCollectionSaveStateAcceptsAPageWithoutAHeader(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		body := rapid.SampledFrom([]string{`{}`, `{"contents":{}}`, `{"header":null}`, `{"contents":{"twoColumnBrowseResultsRenderer":{"tabs":[]}}}`}).Draw(t, "body")
		client := NewClient(Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		_, state, err := client.CollectionSaveState(context.Background(), "PLany", rapid.Bool().Draw(t, "album"))
		if err != nil || state != (LibraryState{}) {
			t.Fatalf("%s: state = %+v, err = %v", body, state, err)
		}
	})
}

func TestTreeWalksPassOverNilObjects(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var root any = (*jsonObject)(nil)
		renderers := 0
		for range rapid.IntRange(0, 5).Draw(t, "levels") {
			members := []jsonMember{{key: "none", value: (*jsonObject)(nil)}, {key: "child", value: []any{(*jsonObject)(nil), root}}}
			if rapid.Bool().Draw(t, "renderer") {
				renderers++
				members = append(members, jsonMember{key: "wanted", value: &jsonObject{}})
			}
			root = &jsonObject{members: members}
		}
		if all, first := findRenderers(root, "wanted"), findRenderer(root, "wanted"); len(all) != renderers || (first != nil) != (renderers > 0) {
			t.Fatalf("found %d renderers, first %v, want %d", len(all), first, renderers)
		}
	})
}
