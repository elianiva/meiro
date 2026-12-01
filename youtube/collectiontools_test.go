package youtube

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRetryAfterPausesForZeroOrInvalidValues(t *testing.T) {
	now := time.Now()
	for value, want := range map[string]time.Duration{
		"5":  5 * time.Second,
		"0":  time.Minute,
		"":   time.Minute,
		"-1": time.Minute,
		"x":  time.Minute,
	} {
		if got := retryAfter(value, now); got != want {
			t.Errorf("retryAfter(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestPrivateReadsAreNotTreatedAsRefusedWrites(t *testing.T) {
	auth, err := NewCookieAuth("SAPISID=test", CookieOptions{})
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(Options{
		CookieAuth: auth,
		HTTPClient: &http.Client{Transport: playlistResponse(`{"error":{"code":400}}`)},
	})
	ctx := PrivateRequest(context.Background())
	if _, err := client.execute(ctx, "browse", map[string]any{}); errors.Is(err, ErrCollectionWriteRefused) {
		t.Fatal("a private read was reported as a refused write")
	}
	if _, err := client.execute(ctx, "playlist/create", map[string]any{}); !errors.Is(err, ErrCollectionWriteRefused) {
		t.Fatalf("a refused private write returned %v", err)
	}
}

// currentOwnedPlaylist mirrors a live browse of a private playlist the
// signed-in channel created, trimmed to the fields the parser reads.
func currentOwnedPlaylist(editID, privacy, deleteID string) string {
	return `{"contents":{"twoColumnBrowseResultsRenderer":{
		"secondaryContents":{"sectionListRenderer":{"contents":[{"musicPlaylistShelfRenderer":{"playlistId":"PLmine","contents":[
			{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"aaaaaaaaaaa"},"menu":{"menuRenderer":{"items":[
				{"menuServiceItemRenderer":{"serviceEndpoint":{"deletePlaylistEndpoint":{"playlistId":"PLmine"}}}}]}}}}]}}]}},
		"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[{"musicEditablePlaylistDetailHeaderRenderer":{
			"playlistId":"PLmine",
			"editHeader":{"musicPlaylistEditHeaderRenderer":{"playlistId":"` + editID + `","privacy":"` + privacy + `","collaborationSettingsDisabled":true}},
			"header":{"musicResponsiveHeaderRenderer":{"title":{"runs":[{"text":"Mine"}]},"buttons":[
				{"buttonRenderer":{"navigationEndpoint":{"playlistEditorEndpoint":{"playlistId":"PLmine"}}}},
				{"menuRenderer":{"items":[
					{"menuNavigationItemRenderer":{"navigationEndpoint":{"addToPlaylistEndpoint":{"playlistId":"PLmine"}}}},
					{"menuNavigationItemRenderer":{"icon":{"iconType":"DELETE"},"navigationEndpoint":{"confirmDialogEndpoint":{"content":{"confirmDialogRenderer":{
						"confirmButton":{"buttonRenderer":{"serviceEndpoint":{"deletePlaylistEndpoint":{"playlistId":"` + deleteID + `"}}}}}}}}}}]}}]}}}}]}}}}]}}}`
}

func TestPrivatePlaylistOwnerReadsTheCurrentTabHeader(t *testing.T) {
	for _, test := range []struct {
		name                      string
		editID, privacy, deleteID string
		want                      bool
	}{
		{"owned private playlist", "PLmine", "PRIVATE", "PLmine", true},
		{"edit header names another playlist", "PLother", "PRIVATE", "PLmine", false},
		{"unlisted playlist", "PLmine", "UNLISTED", "PLmine", false},
		{"delete names another playlist", "PLmine", "PRIVATE", "PLother", false},
	} {
		root := decodeResponse([]byte(currentOwnedPlaylist(test.editID, test.privacy, test.deleteID)))
		if got := privatePlaylistOwner(root, "PLmine"); got != test.want {
			t.Errorf("%s: got %v, want %v", test.name, got, test.want)
		}
	}
}

func TestPrivatePlaylistOwnerIgnoresDeleteCommandsInTrackRows(t *testing.T) {
	// Without the header delete command, a delete in a track row must not count.
	raw := currentOwnedPlaylist("PLmine", "PRIVATE", "PLmine")
	last := strings.LastIndex(raw, "deletePlaylistEndpoint")
	raw = raw[:last] + "otherEndpoint" + raw[last+len("deletePlaylistEndpoint"):]
	if privatePlaylistOwner(decodeResponse([]byte(raw)), "PLmine") {
		t.Fatal("a track row delete command proved ownership")
	}
}

func TestCollectionTrackPageReadsTheOwnedPlaylistTitle(t *testing.T) {
	page := collectionTrackPage(decodeResponse([]byte(currentOwnedPlaylist("PLmine", "PRIVATE", "PLmine"))), false, false)
	if page.Title != "Mine" {
		t.Fatalf("title = %q, want Mine", page.Title)
	}
	if len(page.Items) != 1 || page.Items[0].VideoID != "aaaaaaaaaaa" {
		t.Fatalf("items = %+v", page.Items)
	}
}
