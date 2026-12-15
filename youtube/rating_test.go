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

func TestRateTrackWritesKnownRatingsAndReportsRefusals(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		auth, _ := NewCookieAuth("SAPISID=test", CookieOptions{})
		status, video, signedIn, failure := rapid.SampledFrom([]LikeStatus{Liked, Indifferent, Disliked, LikeUnknown}).Draw(t, "status"), rapid.SampledFrom([]string{"", "  ", "vid-1", "vid-abc"}).Draw(t, "video"), rapid.Bool().Draw(t, "signedIn"), rapid.SampledFrom([]string{"none", "http", "body"}).Draw(t, "failure")
		code, body := http.StatusOK, map[string]string{"none": `{}`, "http": `{"error":{"code":400}}`, "body": `{"error":{"message":"Precondition check failed."}}`}[failure]
		if failure == "http" {
			code = http.StatusBadRequest
		}
		calls, path, payload := 0, "", map[string]any{}
		var cookieAuth *CookieAuth
		if signedIn {
			cookieAuth = auth
		}
		client := NewClient(Options{CookieAuth: cookieAuth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls, path = calls+1, r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&payload)
			return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		err := client.RateTrack(context.Background(), video, status)
		endpoint := map[LikeStatus]string{Liked: "like/like", Indifferent: "like/removelike", Disliked: "like/dislike"}[status]
		sent := signedIn && endpoint != "" && strings.TrimSpace(video) != ""
		target, _ := payload["target"].(map[string]any)
		needle, wantPath := "", ""
		wantCalls := 0
		var wantVideoID any
		if sent {
			needle = map[string]string{"http": "HTTP 400", "body": "Precondition check failed."}[failure]
			wantCalls = 1
			wantPath = "/youtubei/v1/" + endpoint
			wantVideoID = strings.TrimSpace(video)
		}
		if calls != wantCalls || (err == nil) != (sent && failure == "none") || path != wantPath || target["videoId"] != wantVideoID || (needle != "" && (err == nil || !strings.Contains(err.Error(), needle))) {
			t.Fatalf("status=%d video=%q signedIn=%t failure=%s sent=%t err=%v calls=%d path=%q target=%v", status, video, signedIn, failure, sent, err, calls, path, target)
		}
	})
}

func TestParsedItemsCarryTheirLikeStatus(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n, items, want := rapid.IntRange(0, 4).Draw(t, "items"), []string{}, map[string]LikeStatus{}
		for i := range n {
			id, name, hasMenu := fmt.Sprintf("v%d", i), rapid.SampledFrom([]string{"LIKE", "INDIFFERENT", "DISLIKE", "SOMETHING_NEW"}).Draw(t, "status"), rapid.Bool().Draw(t, "menu")
			menu := ""
			if hasMenu {
				menu = fmt.Sprintf(`,"menu":{"menuRenderer":{"topLevelButtons":[{"likeButtonRenderer":{"likeStatus":%q}}]}}`, name)
			}
			items = append(items, fmt.Sprintf(`{"playlistPanelVideoRenderer":{"videoId":%q,"title":{"runs":[{"text":"T%d"}]}%s}}`, id, i, menu))
			want[id] = LikeUnknown
			if hasMenu {
				want[id] = map[string]LikeStatus{"LIKE": Liked, "INDIFFERENT": Indifferent, "DISLIKE": Disliked}[name]
			}
		}
		got := upNextResult(decodeResponse([]byte(fmt.Sprintf(`{"contents":{"playlistPanelRenderer":{"contents":[%s]}}}`, strings.Join(items, ",")))))
		if len(got.Items) != n {
			t.Fatalf("got %d items, want %d", len(got.Items), n)
		}
		for _, item := range got.Items {
			if item.Like != want[item.VideoID] {
				t.Fatalf("%s: like %d, want %d", item.VideoID, item.Like, want[item.VideoID])
			}
		}
	})
}
