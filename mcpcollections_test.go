package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/cookies"
	"github.com/elianiva/meiro/internal/mcpcontrol"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/youtube"
)

func mcpLibraryResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func setMCPLibraryTransport(t *testing.T, a *app, route func(*http.Request, map[string]any) *http.Response) {
	t.Helper()
	auth, err := youtube.NewCookieAuth("SAPISID=test", youtube.CookieOptions{})
	if err != nil {
		t.Fatal(err)
	}
	a.account.session.Peek().client = youtube.NewClient(youtube.Options{
		CookieAuth: auth, APIKey: "test", HTTPClient: &http.Client{Transport: mcpTestTransport(func(r *http.Request) (*http.Response, error) {
			var body map[string]any
			if r.Body != nil {
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return nil, err
				}
			}
			response := route(r, body)
			if response != nil {
				return response, nil
			}
			if err := r.Context().Err(); err != nil {
				return nil, err
			}
			return nil, context.DeadlineExceeded
		})},
	})
}

func mcpLibraryApp(t *testing.T, route func(*http.Request, map[string]any) *http.Response) *app {
	t.Helper()
	a := signedInApp(t)
	a.settings.MCPControl = true
	setMCPLibraryTransport(t, a, route)
	return a
}

func mcpLibraryCall(t *testing.T, a *app, name, args string) (map[string]any, error) {
	t.Helper()
	value, err := a.mcpCall(t.Context(), name, json.RawMessage(args))
	if err != nil {
		if value != nil {
			t.Fatal("failed call returned account data")
		}
		return nil, err
	}
	return value.(map[string]any), nil
}

func mcpOwnerHeader(privacy, editID, deleteID string, collaborator bool) string {
	menu := ""
	if deleteID != "" {
		menu = fmt.Sprintf(`{"menuServiceItemRenderer":{"serviceEndpoint":{"deletePlaylistEndpoint":{"playlistId":%q}}}}`, deleteID)
	}
	return fmt.Sprintf(`{"header":{"musicEditablePlaylistDetailHeaderRenderer":{
		"isCollaborator":%t,"editHeader":{"musicPlaylistEditHeaderRenderer":{"playlistId":%q,"privacy":%q}},
		"header":{"musicDetailHeaderRenderer":{"menu":{"menuRenderer":{"items":[%s]}}}}}}}`, collaborator, editID, privacy, menu)
}

func mcpSaveHeader(id string, saved bool) string {
	return fmt.Sprintf(`{"header":{"musicResponsiveHeaderRenderer":{"title":{"simpleText":"Collection"},"buttons":[
		{"toggleButtonRenderer":{"isToggled":%t,"defaultServiceEndpoint":{"likeEndpoint":{"status":"LIKE","target":{"playlistId":%q}}},
		"toggledServiceEndpoint":{"likeEndpoint":{"status":"INDIFFERENT","target":{"playlistId":%q}}}}}
	]}}}`, saved, id, id)
}

func TestMCPLibraryInputs(t *testing.T) {
	for _, test := range []struct{ name, raw string }{
		{"library_list", `{"limit":null}`},
		{"library_list", `{"limit":1.5}`},
		{"library_list", `{"limit":51}`},
		{"library_list", `{"kind":"songs"}`},
		{"library_list", `{"cursor":""}`},
		{"collection_tracks", `{}`},
		{"collection_tracks", `{"collection_id":"VLLM"}`},
		{"collection_tracks", `{"collection_id":"PL日本語"}`},
		{"playlist_create", `{"title":"   "}`},
		{"playlist_create", `{"title":"bad<"}`},
		{"playlist_create", `{"title":"x","video_ids":[]}`},
		{"playlist_create", `{"title":"x","from_queue":true}`},
		{"playlist_create", fmt.Sprintf(`{"title":%q}`, strings.Repeat("音", 151))},
		{"playlist_add", `{"playlist_id":"PLok"}`},
		{"playlist_add", `{"playlist_id":"PLok","video_ids":[null]}`},
		{"playlist_add", `{"playlist_id":"PLok","video_ids":["aaaaaaaaaaa","aaaaaaaaaaa"]}`},
		{"playlist_add", `{"playlist_id":"MPRok","video_ids":["aaaaaaaaaaa"]}`},
		{"library_save", `{"collection_id":null}`},
		{"library_save", `{"collection_id":"PLok","saved":true}`},
	} {
		if _, err := readMCPLibraryInput(test.name, json.RawMessage(test.raw)); err == nil {
			t.Errorf("accepted %s %s", test.name, test.raw)
		}
	}
	for _, name := range []string{"playlist_create", "playlist_add"} {
		capacity := 50
		if name == "playlist_add" {
			capacity = 25
		}
		videos := make([]string, capacity+1)
		for i := range videos {
			videos[i] = fmt.Sprintf("%011d", i)
		}
		for _, count := range []int{capacity, capacity + 1} {
			args := map[string]any{"title": "  " + strings.Repeat("音", 150) + "  ", "video_ids": videos[:count]}
			if name == "playlist_add" {
				delete(args, "title")
				args["playlist_id"] = "VLPLok"
			}
			raw, _ := json.Marshal(args)
			in, err := readMCPLibraryInput(name, raw)
			if (err == nil) != (count == capacity) || (err == nil && name == "playlist_add" && in.PlaylistID != "PLok") {
				t.Fatalf("%s with %d IDs: %v", name, count, err)
			}
		}
	}
}

func TestMCPPlaylistCreatePrivate(t *testing.T) {
	calls := 0
	a := mcpLibraryApp(t, func(r *http.Request, body map[string]any) *http.Response {
		calls++
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/playlist/create") ||
			body["title"] != "Example" || body["privacyStatus"] != "PRIVATE" ||
			fmt.Sprint(body["videoIds"]) != "[aaaaaaaaaaa bbbbbbbbbbb]" {
			t.Error("incorrect private create request")
		}
		return mcpLibraryResponse(`{"playlistId":"VLPLcreated"}`)
	})
	result, err := mcpLibraryCall(t, a, "playlist_create", `{"title":" Example ","video_ids":["aaaaaaaaaaa","bbbbbbbbbbb"]}`)
	if err != nil || calls != 1 || result["playlist_id"] != "PLcreated" || result["submitted_count"] != 2 {
		t.Fatalf("create = %v, %v, calls %d", result, err, calls)
	}
}

// mcpOwnerShelfPage builds an owned private playlist page whose track shelf
// holds the given video IDs and an optional continuation token.
func mcpOwnerShelfPage(videos []string, token string) string {
	rows := make([]string, len(videos))
	for i, id := range videos {
		rows[i] = fmt.Sprintf(`{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":%q},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Track %d"}]}}}]}}`, id, i)
	}
	continuation := ""
	if token != "" {
		continuation = fmt.Sprintf(`,{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":%q}}}}`, token)
	}
	page := mcpOwnerHeader("PRIVATE", "PLexample", "PLexample", false)
	return page[:len(page)-1] + `,"contents":{"twoColumnBrowseResultsRenderer":{"secondaryContents":{"sectionListRenderer":{"contents":[{"musicPlaylistShelfRenderer":{"contents":[` +
		strings.Join(rows, ",") + continuation + `]}}]}}}}}`
}

func TestMCPPlaylistAddSkipsTracksAlreadyInPlaylist(t *testing.T) {
	for _, test := range []struct {
		name                   string
		first, second          []string
		token                  string
		browses, writes        int
		added, skipped, middle int
	}{
		{"mixed on the first page", []string{"aaaaaaaaaaa"}, nil, "", 1, 1, 1, 1, 1},
		{"all already present", []string{"aaaaaaaaaaa", "bbbbbbbbbbb"}, nil, "", 1, 0, 0, 2, 2},
		{"found on the second page", []string{"ccccccccccc"}, []string{"aaaaaaaaaaa", "bbbbbbbbbbb"}, "cont", 2, 0, 0, 2, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			browses, writes := 0, 0
			var sent []string
			a := mcpLibraryApp(t, func(r *http.Request, body map[string]any) *http.Response {
				if strings.HasSuffix(r.URL.Path, "/browse") {
					browses++
					if body["browseId"] != nil {
						return mcpLibraryResponse(mcpOwnerShelfPage(test.first, test.token))
					}
					rows := make([]string, len(test.second))
					for i, id := range test.second {
						rows[i] = fmt.Sprintf(`{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":%q}}}`, id)
					}
					return mcpLibraryResponse(`{"continuationContents":{"musicPlaylistShelfContinuation":{"contents":[` + strings.Join(rows, ",") + `]}}}`)
				}
				writes++
				actions, _ := body["actions"].([]any)
				for _, item := range actions {
					action, _ := item.(map[string]any)
					sent = append(sent, action["addedVideoId"].(string))
				}
				results := make([]string, len(sent))
				for i, id := range sent {
					results[i] = fmt.Sprintf(`{"playlistEditVideoAddedResultData":{"videoId":%q}}`, id)
				}
				return mcpLibraryResponse(`{"status":"STATUS_SUCCEEDED","playlistEditResults":[` + strings.Join(results, ",") + `]}`)
			})
			result, err := mcpLibraryCall(t, a, "playlist_add", `{"playlist_id":"PLexample","video_ids":["aaaaaaaaaaa","bbbbbbbbbbb"]}`)
			if err != nil {
				t.Fatal(err)
			}
			if browses != test.browses || writes != test.writes {
				t.Fatalf("%d browses and %d writes", browses, writes)
			}
			if test.writes == 1 && fmt.Sprint(sent) != "[bbbbbbbbbbb]" {
				t.Errorf("sent %v", sent)
			}
			if *result["added_count"].(*int) != test.added || *result["skipped_duplicates"].(*int) != test.skipped {
				t.Errorf("counts = %v", result)
			}
			if result["submitted_count"] != 2 {
				t.Errorf("submitted_count = %v", result["submitted_count"])
			}
		})
	}
}

func TestMCPPlaylistBatch(t *testing.T) {
	var diagnostics bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&diagnostics)
	t.Cleanup(func() {
		log.SetOutput(previous)
		if strings.Contains(diagnostics.String(), "private-diagnostic") {
			t.Error("a raw write diagnostic was logged")
		}
	})
	const (
		added           = `{"playlistEditVideoAddedResultData":{"videoId":"aaaaaaaaaaa"}}`
		firstDuplicate  = `{"playlistEditVideoSkippedResultData":{"videoId":"aaaaaaaaaaa","reason":"DUPLICATE"}}`
		secondDuplicate = `{"playlistEditVideoSkippedResultData":{"videoId":"bbbbbbbbbbb","reason":"DUPLICATE"}}`
	)
	for _, test := range []struct {
		name, body, problem string
		added, duplicates   int
	}{
		{"mixed", `{"status":"STATUS_SUCCEEDED","playlistEditResults":[` + added + "," + secondDuplicate + `]}`, "", 1, 1},
		{"all duplicates", `{"status":"STATUS_SUCCEEDED","playlistEditResults":[` + firstDuplicate + "," + secondDuplicate + `]}`, "", 0, 2},
		{"missing", `{"status":"STATUS_SUCCEEDED","playlistEditResults":[` + added + `]}`, "", -1, -1},
		{"partial", `{"status":"STATUS_PARTIALLY_SUCCEEDED","playlistEditResults":[` + added + `]}`, "could not be verified", -1, -1},
		{"unknown", `{"status":"UNRECOGNIZED_SUCCEEDED"}`, "could not be verified", -1, -1},
		{"unmatched", `{"status":"STATUS_SUCCEEDED","playlistEditResults":[{},` + added + `]}`, "could not be verified", -1, -1},
		{"refusal", `{"actions":[{"showEngagementPanelEndpoint":{"identifier":{"tag":"private-diagnostic"}}}]}`, "refused", -1, -1},
		{"throttle", "", "wait 90 seconds", -1, -1},
		{"timeout", "", "could not be verified", -1, -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			browses, writes := 0, 0
			a := mcpLibraryApp(t, func(r *http.Request, body map[string]any) *http.Response {
				if strings.HasSuffix(r.URL.Path, "/browse") {
					browses++
					if body["browseId"] != "VLPLexample" {
						t.Error("incorrect browse ID")
					}
					return mcpLibraryResponse(mcpOwnerHeader("PRIVATE", "PLexample", "PLexample", false))
				}
				writes++
				if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/browse/edit_playlist") || body["playlistId"] != "PLexample" {
					t.Error("incorrect batch endpoint or playlist ID")
				}
				actions, _ := body["actions"].([]any)
				if len(actions) != 2 {
					t.Errorf("action count = %d", len(actions))
				}
				for i, item := range actions {
					action := item.(map[string]any)
					if len(action) != 3 || action["action"] != "ACTION_ADD_VIDEO" || action["dedupeOption"] != "DEDUPE_OPTION_SKIP" ||
						action["addedVideoId"] != []string{"aaaaaaaaaaa", "bbbbbbbbbbb"}[i] {
						t.Errorf("unexpected action %v", action)
					}
				}
				switch test.name {
				case "timeout":
					return nil
				case "throttle":
					response := mcpLibraryResponse("private-diagnostic")
					response.StatusCode = http.StatusTooManyRequests
					response.Header.Set("Retry-After", "90")
					return response
				default:
					return mcpLibraryResponse(test.body)
				}
			})
			args := json.RawMessage(`{"playlist_id":"VLPLexample","video_ids":["aaaaaaaaaaa","bbbbbbbbbbb"]}`)
			result, err := a.mcpCall(t.Context(), "playlist_add", args)
			if browses != 1 || writes != 1 {
				t.Fatalf("%d browses and %d writes", browses, writes)
			}
			if test.problem != "" {
				if err == nil || !strings.Contains(err.Error(), test.problem) || strings.Contains(err.Error(), "private-diagnostic") || result != nil {
					t.Fatalf("expected sanitized %q error, got %v and %v", test.problem, result, err)
				}
				if test.name == "throttle" {
					if _, err := mcpLibraryCall(t, a, "library_list", `{}`); err == nil || !strings.Contains(err.Error(), "wait") || browses != 1 {
						t.Fatal("throttle did not pause reads")
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			batch := result.(map[string]any)
			for key, want := range map[string]int{"added_count": test.added, "skipped_duplicates": test.duplicates} {
				got := batch[key].(*int)
				if (want == -1 && got != nil) || (want != -1 && (got == nil || *got != want)) {
					t.Errorf("%s did not match %d", key, want)
				}
			}
		})
	}
}

func TestMCPLibraryLongThrottleRecovery(t *testing.T) {
	calls := 0
	a := mcpLibraryApp(t, func(_ *http.Request, _ map[string]any) *http.Response {
		calls++
		response := mcpLibraryResponse("{}")
		if calls == 1 {
			response.StatusCode = http.StatusTooManyRequests
			response.Header.Set("Retry-After", "301")
		}
		return response
	})
	t.Cleanup(a.closeMCP)
	if _, err := mcpLibraryCall(t, a, "library_list", "{}"); err == nil || !strings.Contains(err.Error(), "turn AI control off and on") {
		t.Fatalf("long throttle did not explain how to resume: %v", err)
	}
	a.reloadSettings([]byte(`{"mcpControl":false}`))
	a.reloadSettings([]byte(`{"mcpControl":true}`))
	if _, err := mcpLibraryCall(t, a, "library_list", "{}"); err == nil || !strings.Contains(err.Error(), "wait") || calls != 1 {
		t.Fatalf("toggling early bypassed the pause: %v, %d requests", err, calls)
	}
	a.mcpLibrary.pauseUntil = time.Now().Add(-time.Second)
	a.mcpLibrary.limits[0] = mcpcontrol.Limiter{} // The read budget also expires during the simulated wait.
	if _, err := mcpLibraryCall(t, a, "library_list", "{}"); !errors.Is(err, errMCPLibraryReenable) || calls != 1 {
		t.Fatalf("library resumed before AI control was toggled: %v, %d requests", err, calls)
	}
	a.reloadSettings([]byte(`{"mcpControl":false}`))
	a.reloadSettings([]byte(`{"mcpControl":true}`))
	if _, err := mcpLibraryCall(t, a, "library_list", "{}"); err != nil || calls != 2 {
		t.Fatalf("library did not resume after toggling: %v, %d requests", err, calls)
	}
}

func TestMCPRejectPlaylistWithoutPrivateOwnership(t *testing.T) {
	for _, header := range []string{
		mcpOwnerHeader("PUBLIC", "PLexample", "PLexample", false),
		mcpOwnerHeader("PRIVATE", "PLexample", "PLexample", true),
		mcpOwnerHeader("PRIVATE", "PLexample", "", false),
		mcpOwnerHeader("", "PLexample", "PLexample", false),
		mcpOwnerHeader("PRIVATE", "PLwrong", "PLexample", false),
		mcpOwnerHeader("PRIVATE", "PLexample", "PLwrong", false),
		`{"header":{"musicDetailHeaderRenderer":{"title":{"simpleText":"Public"}}}}`,
	} {
		calls := 0
		a := mcpLibraryApp(t, func(_ *http.Request, _ map[string]any) *http.Response {
			calls++
			return mcpLibraryResponse(header)
		})
		_, err := mcpLibraryCall(t, a, "playlist_add", `{"playlist_id":"PLexample","video_ids":["aaaaaaaaaaa"]}`)
		if calls != 1 || !errors.Is(err, youtube.ErrPrivatePlaylistOwner) {
			t.Fatalf("ownership gate = %v, calls %d", err, calls)
		}
	}
}

func TestMCPLibrarySave(t *testing.T) {
	for _, test := range []struct {
		name, id, browseID, target, problem string
		saved                               bool
		browses, writes                     int
	}{
		{"album", "MPRexample", "MPRexample", "OLAK5uy_example", "", false, 2, 1},
		{"playlist", "VLPLexample", "VLPLexample", "PLexample", "", false, 2, 1},
		{"already saved", "PLexample", "VLPLexample", "PLexample", "", true, 1, 0},
		{"mismatch", "PLexample", "VLPLexample", "PLwrong", "matching save target", false, 1, 0},
		{"wrong album target", "MPRexample", "MPRexample", "MPRexample", "matching save target", false, 1, 0},
		{"refusal", "PLexample", "VLPLexample", "PLexample", "refused", false, 1, 1},
		{"unverified", "PLexample", "VLPLexample", "PLexample", "could not be verified", false, 2, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			browses, writes := 0, 0
			a := mcpLibraryApp(t, func(r *http.Request, body map[string]any) *http.Response {
				if strings.HasSuffix(r.URL.Path, "/browse") {
					browses++
					if body["browseId"] != test.browseID {
						t.Error("incorrect preflight or verification browse ID")
					}
					return mcpLibraryResponse(mcpSaveHeader(test.target, test.saved || (writes == 1 && test.name != "unverified")))
				}
				writes++
				if !strings.HasSuffix(r.URL.Path, "/like/like") || body["target"].(map[string]any)["playlistId"] != test.target {
					t.Error("incorrect save endpoint or target")
				}
				if test.name == "refusal" {
					return mcpLibraryResponse(`{"actions":[{"showEngagementPanelEndpoint":{}}]}`)
				}
				return mcpLibraryResponse(`{}`)
			})
			result, err := mcpLibraryCall(t, a, "library_save", fmt.Sprintf(`{"collection_id":%q}`, test.id))
			if browses != test.browses || writes != test.writes || a.account.session.Peek() == nil {
				t.Fatalf("browses %d, writes %d, signed in %v", browses, writes, a.account.session.Peek() != nil)
			}
			if test.problem != "" {
				if err == nil || !strings.Contains(err.Error(), test.problem) {
					t.Fatalf("save = %v, %v", result, err)
				}
			} else if err != nil || result["saved"] != true || result["changed"] != !test.saved ||
				result["collection_id"] != strings.TrimPrefix(test.id, "VL") {
				t.Fatalf("save = %v, %v", result, err)
			}
		})
	}
}

func TestMCPLibrarySettings(t *testing.T) {
	a := mcpLibraryApp(t, func(_ *http.Request, _ map[string]any) *http.Response {
		return mcpLibraryResponse("{}")
	})
	a.saver.Path = filepath.Join(t.TempDir(), "settings.json")
	t.Cleanup(a.saver.Wait)
	a.reloadSettings([]byte(`{"mcpControl":false,"mcpLibraryPlaylistAccess":true}`))
	if _, err := mcpLibraryCall(t, a, "library_list", "{}"); !errors.Is(err, errMCPDisabled) {
		t.Fatalf("disabled profile allowed library access: %v", err)
	}
	a.reloadSettings([]byte(`{"mcpControl":true}`))
	if _, err := mcpLibraryCall(t, a, "library_list", "{}"); err != nil {
		t.Fatalf("existing enabled profile could not use library access: %v", err)
	}
	a.router.Push("/settings")
	tester := ui.NewTester(a.view, 1200, 1200)
	if err := tester.Click("Search settings"); err != nil {
		t.Fatal(err)
	}
	tester.Type("mcp")
	if tester.HasText("Allow library and playlist access") {
		t.Fatal("settings still show a separate library switch")
	}
	if err := tester.Click("Allow AI control"); err != nil || a.settings.MCPControl {
		t.Fatalf("cannot turn off AI control: %v", err)
	}
	if _, err := mcpLibraryCall(t, a, "library_list", "{}"); !errors.Is(err, errMCPDisabled) {
		t.Fatalf("turning off AI control did not revoke library access: %v", err)
	}
	a.saver.Wait()
	if saved := settings.Load(a.saver.Path); saved.MCPControl {
		t.Fatal("AI control setting was not persisted")
	}
}

func TestMCPLibraryPagination(t *testing.T) {
	row := func(id string) string {
		return fmt.Sprintf(`{"musicTwoRowItemRenderer":{"title":{"simpleText":%q},"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}}}`, id, id)
	}
	page := func(global, section string, rows ...string) string {
		return fmt.Sprintf(`{"contents":{"gridRenderer":{"contents":[%s],"continuations":[{"nextContinuationData":{"continuation":%q}}]}},"continuations":[{"nextContinuationData":{"continuation":%q}}]}`,
			strings.Join(rows, ","), section, global)
	}
	calls := 0
	a := mcpLibraryApp(t, func(_ *http.Request, body map[string]any) *http.Response {
		calls++
		switch body["continuation"] {
		case nil:
			return mcpLibraryResponse(page("page-token", "section-token", row("VLPLone"), row("PLone"), row("MPRalbum"), row("PLtwo")))
		case "page-token":
			return mcpLibraryResponse(page("page-token", "", row("VLLM"), row("UCartist")))
		case "section-token":
			return mcpLibraryResponse(page("", "section-token", row("PLthree")))
		default:
			t.Error("unexpected continuation")
			return mcpLibraryResponse("{}")
		}
	})
	wants := []string{"PLone", "MPRalbum", "PLtwo", "", "PLthree"}
	cursor := ""
	for i, want := range wants {
		args := `{"kind":"all","limit":1}`
		if cursor != "" {
			args = fmt.Sprintf(`{"kind":"all","limit":1,"cursor":%q}`, cursor)
		}
		// Advance the shared budget for each step without sleeping.
		a.mcpLibrary.limits[0] = mcpcontrol.Limiter{}
		reply, err := mcpLibraryCall(t, a, "library_list", args)
		if err != nil {
			t.Fatal(err)
		}
		items := reply["items"].([]any)
		if want == "" && len(items) != 0 || want != "" && (len(items) != 1 || items[0].(map[string]string)["collection_id"] != want) {
			t.Fatalf("page %d = %v", i, items)
		}
		old := cursor
		cursor, _ = reply["next_cursor"].(string)
		more := i != len(wants)-1
		if reply["has_more"] != more || (cursor != "") != more || (more && (cursor == old || strings.Contains(cursor, "token") || len(cursor) > 128)) {
			t.Fatalf("invalid continuation on page %d", i)
		}
		if calls != []int{1, 1, 1, 2, 3}[i] {
			t.Fatalf("page %d used %d requests", i, calls)
		}
	}
}

func TestMCPCollectionTrackPagination(t *testing.T) {
	const row = `{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"aaaaaaaaaaa"},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Track"}]}}}]}}`
	const suggestion = `{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"sssssssssss"},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Suggested"}]}}}]}}`
	calls := 0
	a := mcpLibraryApp(t, func(_ *http.Request, body map[string]any) *http.Response {
		calls++
		switch body["continuation"] {
		case nil:
			return mcpLibraryResponse(`{"header":{"musicDetailHeaderRenderer":{"title":{"simpleText":"Collection"}}},"contents":{"sectionListRenderer":{"contents":[
				{"musicPlaylistShelfRenderer":{"contents":[` + row + "," + row + `],"continuations":[{"nextContinuationData":{"continuation":"shelf-token"}}]}},
				{"musicShelfRenderer":{"contents":[` + suggestion + `]}}
			]}},"continuations":[{"nextContinuationData":{"continuation":"suggestions-token"}}]}`)
		case "shelf-token":
			return mcpLibraryResponse(`{"onResponseReceivedActions":[{"appendContinuationItemsAction":{"targetId":"playlist-suggestions","continuationItems":[` + suggestion + `]}},{"appendContinuationItemsAction":{"continuationItems":[
				` + row + `,{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"appended-token"}}}}
			]}}]}`)
		case "appended-token":
			return mcpLibraryResponse(`{"continuationContents":{"musicPlaylistShelfContinuation":{"contents":[` + row + `]}}}`)
		default:
			t.Error("fetched a suggestions continuation")
			return mcpLibraryResponse("{}")
		}
	})
	cursor := ""
	for i := range 4 {
		args := `{"collection_id":"VLPLexample","limit":1}`
		if cursor != "" {
			args = fmt.Sprintf(`{"collection_id":"VLPLexample","limit":1,"cursor":%q}`, cursor)
		}
		a.mcpLibrary.limits[0] = mcpcontrol.Limiter{}
		reply, err := mcpLibraryCall(t, a, "collection_tracks", args)
		if err != nil {
			t.Fatal(err)
		}
		items := reply["items"].([]any)
		if len(items) != 1 || items[0].(map[string]string)["video_id"] != "aaaaaaaaaaa" ||
			reply["title"] != "Collection" || reply["collection_id"] != "PLexample" {
			t.Fatalf("page %d = %v", i, reply)
		}
		cursor, _ = reply["next_cursor"].(string)
		if calls != []int{1, 1, 2, 3}[i] || reply["has_more"] != (i < 3) {
			t.Fatalf("page %d has %d requests and has_more %v", i, calls, reply["has_more"])
		}
	}
}

func TestMCPCursorBindingAndDelivery(t *testing.T) {
	now := time.Now()
	first, other := &session{accountIndex: 1}, &session{accountIndex: 2}
	next := "old"
	input := mcpLibraryInput{tool: "library_list", Kind: "all", Limit: 1, Cursor: &next}
	scan := &mcpLibraryCursor{tool: input.tool, kind: input.Kind, limit: input.Limit, session: first, expires: now.Add(mcpCursorTTL), busy: true}
	state := mcpLibraryState{cursors: map[string]*mcpLibraryCursor{next: scan}}
	if _, err := state.openScan(input, first, now); err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Fatal("overlapping call reused the cursor")
	}
	scan.busy = false
	if _, err := state.openScan(input, other, now); !errors.Is(err, errMCPLibraryCursor) {
		t.Fatal("cursor crossed sessions")
	}
	for _, wrong := range []mcpLibraryInput{
		{tool: "collection_tracks", Kind: "all", Limit: 1, Cursor: &next},
		{tool: "library_list", Kind: "playlists", Limit: 1, Cursor: &next},
		{tool: "library_list", Kind: "all", Limit: 2, Cursor: &next},
	} {
		if _, err := state.openScan(wrong, first, now); !errors.Is(err, errMCPLibraryCursor) {
			t.Fatal("cursor crossed tools or parameters")
		}
	}
	if _, err := state.openScan(input, first, now); err != nil {
		t.Fatal("rejected calls consumed a cursor")
	}
	if _, err := state.openScan(input, first, now.Add(mcpCursorTTL)); !errors.Is(err, errMCPLibraryCursor) {
		t.Fatal("idle cursor did not expire")
	}
	state.cursors[next] = scan
	scan.pages = 100
	if _, err := state.openScan(input, first, now); !errors.Is(err, errMCPLibraryScanLimit) {
		t.Fatal("scan passed 100 pages")
	}
}

func TestMCPLibraryScanFailsWhenTokensRunOut(t *testing.T) {
	scan := &mcpLibraryCursor{tool: "library_list", kind: "all", limit: 1, seenTokens: map[string]bool{}, seenIDs: map[string]bool{}}
	for i := range 100 {
		scan.seenTokens[strconv.Itoa(i)] = true
	}
	var state mcpLibraryState
	op := &mcpLibraryOp{input: mcpLibraryInput{tool: "library_list", Kind: "all", Limit: 1}, scan: scan}
	page := &youtube.BrowseResult{ContinuationToken: "new"}
	if _, err := state.deliverScan(op, page); !errors.Is(err, errMCPLibraryScanLimit) {
		t.Fatalf("a scan with more than 100 tokens returned %v", err)
	}
}

func TestMCPLibraryAccessChanges(t *testing.T) {
	for _, phase := range []string{"before", "preflight", "post"} {
		for _, change := range []string{"revoke", "sign out", "channel"} {
			if phase == "before" && change == "channel" {
				continue
			}
			t.Run(phase+"/"+change, func(t *testing.T) {
				var a *app
				update := func() {
					switch change {
					case "revoke":
						a.reloadSettings([]byte(`{"mcpControl":false}`))
					case "sign out":
						a.signOut()
					case "channel":
						next := *a.account.session.Peek()
						next.channel = "test-channel"
						a.useSession(&next, sessionSource{})
					}
				}
				browses, writes := 0, 0
				a = mcpLibraryApp(t, func(r *http.Request, body map[string]any) *http.Response {
					switch {
					case strings.HasSuffix(r.URL.Path, "/browse") && body["browseId"] == "VLPLexample":
						browses++
						if phase == "preflight" {
							update()
						}
						return mcpLibraryResponse(mcpOwnerHeader("PRIVATE", "PLexample", "PLexample", false))
					case strings.HasSuffix(r.URL.Path, "/browse/edit_playlist"):
						writes++
						if phase == "post" {
							update()
						}
						return mcpLibraryResponse(`{"status":"STATUS_SUCCEEDED"}`)
					default:
						return mcpLibraryResponse("{}")
					}
				})
				if phase == "before" {
					update()
				}
				args := `{"playlist_id":"PLexample","video_ids":["aaaaaaaaaaa"]}`
				if _, err := mcpLibraryCall(t, a, "playlist_add", args); err == nil ||
					phase == "post" && !errors.Is(err, errMCPLibraryUnknown) {
					t.Fatalf("unexpected cancellation result %v", err)
				}
				want := map[string][2]int{"before": {0, 0}, "preflight": {1, 0}, "post": {1, 1}}[phase]
				if browses != want[0] || writes != want[1] {
					t.Fatalf("browses %d, writes %d", browses, writes)
				}
				if _, err := mcpLibraryCall(t, a, "library_list", "{}"); (err == nil) != (change == "channel") {
					t.Fatalf("unexpected library access after %s: %v", change, err)
				}
			})
		}
	}
}

func TestMCPLibrarySharedWriteBudget(t *testing.T) {
	now := time.Now()
	var state mcpLibraryState
	for i, name := range []string{"playlist_add", "library_save", "playlist_create", "playlist_add", "library_save", "playlist_create"} {
		if err := state.charge(now.Add(time.Duration(i)*5*time.Second), name); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.charge(now.Add(30*time.Second), "playlist_add"); err == nil {
		t.Fatal("shared rolling write limit was bypassed")
	}
	if err := state.charge(now.Add(time.Minute), "playlist_add"); err != nil {
		t.Fatal("rejected write consumed the budget")
	}
	calls := 0
	a := mcpLibraryApp(t, func(_ *http.Request, _ map[string]any) *http.Response {
		calls++
		return mcpLibraryResponse("{}")
	})
	if _, err := mcpLibraryCall(t, a, "playlist_create", `{"title":""}`); err == nil {
		t.Fatal("invalid create passed")
	}
	if _, err := mcpLibraryCall(t, a, "playlist_create", `{"title":"valid"}`); !errors.Is(err, errMCPLibraryUnknown) {
		t.Fatalf("valid request did not reach transport: %v", err)
	}
	if _, err := mcpLibraryCall(t, a, "library_save", `{"collection_id":"PLexample"}`); err == nil || !strings.Contains(err.Error(), "wait") || calls != 1 {
		t.Fatal("write attempt did not charge the shared budget")
	}
}

func TestMCPLibrarySessionRecheck(t *testing.T) {
	for _, renew := range []bool{false, true} {
		t.Run(fmt.Sprintf("renew=%t", renew), func(t *testing.T) {
			browseCalls, checks, imports := 0, 0, 0
			a := mcpLibraryApp(t, func(_ *http.Request, _ map[string]any) *http.Response {
				browseCalls++
				response := mcpLibraryResponse("private-diagnostic")
				response.StatusCode = http.StatusUnauthorized
				return response
			})
			a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
				return youtube.NewClient(youtube.Options{CookieAuth: auth, APIKey: "test", HTTPClient: &http.Client{
					Transport: mcpTestTransport(func(r *http.Request) (*http.Response, error) {
						if strings.HasSuffix(r.URL.Path, "/account/account_menu") {
							checks++
							if renew && r.Header.Get("Cookie") == "SAPISID=fresh" {
								return mcpLibraryResponse(`{"activeAccountHeaderRenderer":{"accountName":{"simpleText":"Channel"},"email":{"simpleText":"test@example.test"}}}`), nil
							}
							return mcpLibraryResponse("{}"), nil
						}
						return mcpLibraryResponse("{}"), nil
					}),
				}})
			}
			a.account.session.Peek().details.Email = "test@example.test"
			a.settings.AccountEmail = "test@example.test"
			if renew {
				a.settings.SignInSource = "Fake Browser"
				a.account.sources = func() []cookies.Source {
					return []cookies.Source{{Label: a.settings.SignInSource, Read: func(context.Context) (string, error) {
						imports++
						return "SAPISID=fresh", nil
					}}}
				}
			} else {
				a.account.sources = func() []cookies.Source { return nil }
			}
			before := a.account.session.Peek()
			_, err := mcpLibraryCall(t, a, "library_list", "{}")
			if err == nil || strings.Contains(err.Error(), "private-diagnostic") || browseCalls != 1 {
				t.Fatalf("unexpected rejected read: %v", err)
			}
			if renew {
				if checks != 2 || imports != 1 || a.account.session.Peek() == nil || a.account.session.Peek() == before || !a.settings.MCPControl {
					t.Fatal("same-account renewal should replace the session and preserve AI control")
				}
			} else if checks != 1 || a.account.session.Peek() != nil || a.account.expired.Peek() == "" || !a.settings.MCPControl {
				t.Fatal("confirmed expiry should clear the session and preserve AI control")
			}
		})
	}
}

func TestMCPLibraryConcurrentWritesAndSignedOutGate(t *testing.T) {
	calls := 0
	a := mcpLibraryApp(t, func(_ *http.Request, _ map[string]any) *http.Response {
		calls++
		return mcpLibraryResponse(`{"playlistId":"PLcreated"}`)
	})
	var work func()
	a.run = func(fn func()) { work = fn }
	first, err := a.startMCPLibrary(t.Context(), "playlist_create", json.RawMessage(`{"title":"First client"}`), make(chan struct{}))
	if err != nil || work == nil {
		t.Fatal("could not schedule first write")
	}
	if _, err := mcpLibraryCall(t, a, "library_save", `{"collection_id":"PLexample"}`); !errors.Is(err, errMCPLibraryBusy) || calls != 0 {
		t.Fatal("another client passed the in-flight write guard")
	}
	work()
	if result := <-first.result; result.err != nil || calls != 1 {
		t.Fatalf("scheduled write = %v, requests %d", result.err, calls)
	}
	a.account.session.Set(nil)
	if _, err := mcpLibraryCall(t, a, "library_list", `{}`); !errors.Is(err, errMCPLibrarySession) || calls != 1 {
		t.Fatal("signed-out read passed the session guard")
	}
}
