package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

func TestAddToPlaylistTellsDuplicatesFromRefusals(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		auth, _ := NewCookieAuth("SAPISID=test", CookieOptions{})
		suffix := tear.StringMatching(`[A-Za-z0-9]{1,6}`).Draw(t, "suffix")
		playlist, video := "PL"+suffix, "vid-"+suffix
		replyKind := tear.SampledFrom([]string{"duplicate", "wrongVideo", "wrongDedupe", "empty"}).Draw(t, "reply")
		actions := map[string]string{"duplicate": fmt.Sprintf(`[{"addedVideoId":%q,"dedupeOption":"DEDUPE_OPTION_SKIP"}]`, video), "wrongVideo": fmt.Sprintf(`[{"addedVideoId":%q,"dedupeOption":"DEDUPE_OPTION_SKIP"}]`, video+"x"), "wrongDedupe": fmt.Sprintf(`[{"addedVideoId":%q,"dedupeOption":"DEDUPE_OPTION_NONE"}]`, video), "empty": "[]"}[replyKind]
		body := fmt.Sprintf(`{"status":"STATUS_FAILED","actions":[{"addToToastAction":{"item":{"notificationActionRenderer":{"actionButton":{"buttonRenderer":{"command":{"playlistEditEndpoint":{"playlistId":%q,"actions":%s}}}}}}}}]}`, playlist, actions)
		payload := map[string]any{}
		client := NewClient(Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			_ = json.NewDecoder(r.Body).Decode(&payload)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		input := " " + playlist + " "
		if tear.Bool().Draw(t, "vl") {
			input = "VL" + playlist
		}
		_, err := client.AddToPlaylist(context.Background(), input, video)
		if err == nil || errors.Is(err, ErrAlreadyInPlaylist) != (replyKind == "duplicate") {
			t.Fatalf("reply=%s: err = %v", replyKind, err)
		}
		gotActions, _ := payload["actions"].([]any)
		if payload["playlistId"] != playlist || len(gotActions) != 1 || !strings.Contains(fmt.Sprint(gotActions), "action:ACTION_ADD_VIDEO") || !strings.Contains(fmt.Sprint(gotActions), "addedVideoId:"+video) {
			t.Fatalf("payload = %#v", payload)
		}
	})
}

// A caller can tell the new entry from others of the same song.
func TestAddToPlaylistReturnsTheNewEntry(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		auth, _ := NewCookieAuth("SAPISID=test", CookieOptions{})
		entry := tear.StringMatching(`[A-F0-9]{0,16}`).Draw(t, "entry")
		body := `{"status":"STATUS_SUCCEEDED"}`
		if entry != "" {
			body = fmt.Sprintf(`{"status":"STATUS_SUCCEEDED","playlistEditResults":[{"playlistEditVideoAddedResultData":{"videoId":"video","setVideoId":%q}}]}`, entry)
		}
		client := NewClient(Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		if got, err := client.AddToPlaylist(context.Background(), "PLone", "video"); err != nil || got != entry {
			t.Fatalf("got %q, %v, want %q", got, err, entry)
		}
	})
}

func TestRemoveFromPlaylistSendsOccurrenceAndReportsRefusals(t *testing.T) {
	var logged strings.Builder
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	tear.Check(t, func(t *tear.T) {
		logged.Reset()
		auth, _ := NewCookieAuth("SAPISID=test", CookieOptions{})
		suffix := tear.StringMatching(`[A-Za-z0-9]{1,6}`).Draw(t, "suffix")
		playlist, entry := "PL"+suffix, "entry-"+suffix
		status := tear.SampledFrom([]string{"STATUS_SUCCEEDED", "STATUS_INVALID_PLAYLIST_SET_VIDEO_ID"}).Draw(t, "status")
		body := fmt.Sprintf(`{"status":%q}`, status)
		payload := map[string]any{}
		client := NewClient(Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			_ = json.NewDecoder(r.Body).Decode(&payload)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		input := " " + playlist + " "
		if tear.Bool().Draw(t, "vl") {
			input = "VL" + playlist
		}
		err := client.RemoveFromPlaylist(context.Background(), input, entry)
		wantErr := status != "STATUS_SUCCEEDED"
		if (err != nil) != wantErr || (wantErr && (!strings.Contains(err.Error(), status) || !strings.Contains(logged.String(), "body="+body))) {
			t.Fatalf("status=%q err=%v logged=%q", status, err, logged.String())
		}
		gotActions, _ := payload["actions"].([]any)
		if payload["playlistId"] != playlist || len(gotActions) != 1 || !strings.Contains(fmt.Sprint(gotActions), "action:ACTION_REMOVE_VIDEO") || !strings.Contains(fmt.Sprint(gotActions), "setVideoId:"+entry) {
			t.Fatalf("payload = %#v", payload)
		}
	})
}
