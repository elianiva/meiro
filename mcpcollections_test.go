package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/elianiva/meiro/internal/cookies"
	"github.com/elianiva/meiro/internal/mcpcontrol"
	"github.com/elianiva/meiro/youtube"
)

func mcpLibraryResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func setMCPLibraryTransport(t rapid.TB, a *app, route func(*http.Request, map[string]any) *http.Response) {
	auth, err := youtube.NewCookieAuth("SAPISID=test", youtube.CookieOptions{})
	mcpRequire(t, err == nil, "%v", err)
	a.account.session.Peek().client = youtube.NewClient(youtube.Options{CookieAuth: auth, APIKey: "test", HTTPClient: &http.Client{Transport: artworkTransport(func(r *http.Request) (*http.Response, error) {
		var body map[string]any
		if r.Body != nil {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return nil, err
			}
		}
		if response := route(r, body); response != nil {
			return response, nil
		}
		return nil, context.DeadlineExceeded
	})}})
}

func mcpLibraryApp(r *mcpRapidTB, route func(*http.Request, map[string]any) *http.Response) *app {
	a := r.signedIn()
	a.settings.MCPControl = true
	setMCPLibraryTransport(r, a, route)
	return a
}

func mcpLibraryCall(t *rapid.T, a *app, name, args string) (map[string]any, error) {
	value, err := a.mcpCall(t.Context(), name, json.RawMessage(args))
	if err != nil {
		mcpRequire(t, value == nil, "failed call returned account data")
		return nil, err
	}
	return value.(map[string]any), nil
}

func mcpOwnerHeader(privacy, editID, deleteID string, collaborator bool) string {
	menu := ""
	if deleteID != "" {
		menu = fmt.Sprintf(`{"menuServiceItemRenderer":{"serviceEndpoint":{"deletePlaylistEndpoint":{"playlistId":%q}}}}`, deleteID)
	}
	return fmt.Sprintf(`{"header":{"musicEditablePlaylistDetailHeaderRenderer":{"isCollaborator":%t,"editHeader":{"musicPlaylistEditHeaderRenderer":{"playlistId":%q,"privacy":%q}},"header":{"musicDetailHeaderRenderer":{"menu":{"menuRenderer":{"items":[%s]}}}}}}}`, collaborator, editID, privacy, menu)
}

func mcpSaveHeader(id string, saved bool) string {
	return fmt.Sprintf(`{"header":{"musicResponsiveHeaderRenderer":{"title":{"simpleText":"Collection"},"buttons":[{"toggleButtonRenderer":{"isToggled":%t,"defaultServiceEndpoint":{"likeEndpoint":{"status":"LIKE","target":{"playlistId":%q}}},"toggledServiceEndpoint":{"likeEndpoint":{"status":"INDIFFERENT","target":{"playlistId":%q}}}}}]}}}`, saved, id, id)
}

func TestMCPLibraryInputValidation(t *testing.T) {
	bad := map[string][]string{
		"library_list":      {`{"limit":null}`, `{"limit":1.5}`, `{"limit":51}`, `{"kind":"songs"}`, `{"cursor":""}`},
		"collection_tracks": {`{}`, `{"collection_id":"VLLM"}`, `{"collection_id":"PL日本語"}`},
		"playlist_create":   {`{"title":"   "}`, `{"title":"bad<"}`, `{"title":"x","video_ids":[]}`, `{"title":"x","from_queue":true}`, fmt.Sprintf(`{"title":%q}`, strings.Repeat("音", 151))},
		"playlist_add":      {`{"playlist_id":"PLok"}`, `{"playlist_id":"PLok","video_ids":[null]}`, `{"playlist_id":"PLok","video_ids":["aaaaaaaaaaa","aaaaaaaaaaa"]}`, `{"playlist_id":"MPRok","video_ids":["aaaaaaaaaaa"]}`},
		"library_save":      {`{"collection_id":null}`, `{"collection_id":"PLok","saved":true}`},
	}
	mcpCheck(t, func(rt *rapid.T, _ *mcpRapidTB) {
		tool := rapid.SampledFrom(slices.Sorted(maps.Keys(bad))).Draw(rt, "tool")
		args := rapid.SampledFrom(bad[tool]).Draw(rt, "bad")
		_, err := readMCPLibraryInput(tool, json.RawMessage(args))
		mcpRequire(rt, err != nil, "%s accepted %s", tool, args)
	})
}

func TestMCPPlaylistCreatePrivate(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		suffix := rapid.StringOfN(rapid.RuneFrom(mcpTestAlphabet), 1, 12, -1).Draw(rt, "suffix")
		title := "T" + rapid.StringOfN(rapid.RuneFrom([]rune("abcdefghijklmnopqrstuvwxyz ")), 0, 19, -1).Draw(rt, "title")
		videos := make([]string, rapid.SampledFrom([]int{1, 2, 5, 50}).Draw(rt, "n"))
		for i := range videos {
			videos[i] = fmt.Sprintf("%011d", i)
		}
		calls, seen := 0, map[string]any{}
		a := mcpLibraryApp(r, func(req *http.Request, body map[string]any) *http.Response {
			calls, seen = calls+1, body
			mcpRequire(rt, req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/playlist/create"), "request %s %s", req.Method, req.URL.Path)
			return mcpLibraryResponse(fmt.Sprintf(`{"playlistId":"VLPL%s"}`, suffix))
		})
		raw, _ := json.Marshal(map[string]any{"title": " " + title + " ", "video_ids": videos})
		result, err := mcpLibraryCall(rt, a, "playlist_create", string(raw))
		wantTitle := strings.TrimSpace(title)
		mcpRequire(rt, err == nil && calls == 1 && seen["title"] == wantTitle && seen["privacyStatus"] == "PRIVATE" && fmt.Sprint(seen["videoIds"]) == fmt.Sprint(videos), "private create: %v %v %v", result, err, seen)
		mcpRequire(rt, result["playlist_id"] == "PL"+suffix && result["privacy"] == "PRIVATE" && result["submitted_count"] == len(videos) && result["title"] == wantTitle, "create result: %v", result)
	})
}

func TestMCPPlaylistAdd(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		n := rapid.SampledFrom([]int{1, 2, 5, 25}).Draw(rt, "n")
		var first, second, missing, all []string
		buckets := [3]*[]string{&first, &second, &missing}
		for i := range n {
			id := fmt.Sprintf("%011d", i)
			all = append(all, id)
			b := rapid.IntRange(0, 2).Draw(rt, fmt.Sprintf("place%d", i))
			*buckets[b] = append(*buckets[b], id)
		}
		row := func(id string) string {
			return fmt.Sprintf(`{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":%q}}}`, id)
		}
		firstRows, secondRows := make([]string, len(first)), make([]string, len(second))
		for i, id := range first {
			firstRows[i] = row(id)
		}
		for i, id := range second {
			secondRows[i] = row(id)
		}
		firstJSON := strings.Join(firstRows, ",")
		if len(second) > 0 {
			if len(first) > 0 {
				firstJSON += ","
			}
			firstJSON += `{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"cont"}}}}`
		}
		h := mcpOwnerHeader("PRIVATE", "PLexample", "PLexample", false)
		firstPage := h[:len(h)-1] + `,"contents":{"twoColumnBrowseResultsRenderer":{"secondaryContents":{"sectionListRenderer":{"contents":[{"musicPlaylistShelfRenderer":{"contents":[` + firstJSON + `]}}]}}}}}`
		secondPage := `{"continuationContents":{"musicPlaylistShelfContinuation":{"contents":[` + strings.Join(secondRows, ",") + `]}}}`
		calls, writes := 0, 0
		var sent []string
		a := mcpLibraryApp(r, func(req *http.Request, body map[string]any) *http.Response {
			if strings.HasSuffix(req.URL.Path, "/browse") {
				calls++
				if body["browseId"] != nil {
					return mcpLibraryResponse(firstPage)
				}
				return mcpLibraryResponse(secondPage)
			}
			writes++
			for _, item := range body["actions"].([]any) {
				sent = append(sent, item.(map[string]any)["addedVideoId"].(string))
			}
			results := make([]string, len(sent))
			for i, id := range sent {
				results[i] = fmt.Sprintf(`{"playlistEditVideoAddedResultData":{"videoId":%q}}`, id)
			}
			return mcpLibraryResponse(`{"status":"STATUS_SUCCEEDED","playlistEditResults":[` + strings.Join(results, ",") + `]}`)
		})
		raw, _ := json.Marshal(map[string]any{"playlist_id": "PLexample", "video_ids": all})
		result, err := mcpLibraryCall(rt, a, "playlist_add", string(raw))
		wantBrowses, wantWrites := 2, 1
		if len(second) == 0 {
			wantBrowses = 1
		}
		if len(missing) == 0 {
			wantWrites = 0
		}
		mcpRequire(rt, err == nil && calls == wantBrowses && writes == wantWrites && (wantWrites == 0 || slices.Equal(sent, missing)), "err %v, %d/%d browses, %d/%d writes, sent %v want %v", err, calls, wantBrowses, writes, wantWrites, sent, missing)
		mcpRequire(rt, *result["added_count"].(*int) == len(missing) && *result["skipped_duplicates"].(*int) == n-len(missing) && result["submitted_count"] == n, "counts = %v", result)
	})
}

func TestMCPPlaylistBatch(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		scenario := rapid.SampledFrom([]string{"verified", "missing", "partial", "unknown", "unmatched", "refused", "timeout"}).Draw(rt, "scenario")
		n := rapid.IntRange(1, 4).Draw(rt, "n")
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf("%011d", i)
		}
		var mask []bool
		if scenario == "verified" {
			mask = rapid.SliceOfN(rapid.Bool(), n, n).Draw(rt, "mask")
		}
		browses, writes := 0, 0
		plain := map[string]string{"missing": `{"status":"STATUS_SUCCEEDED","playlistEditResults":[]}`, "partial": `{"status":"STATUS_PARTIALLY_SUCCEEDED","playlistEditResults":[]}`, "unknown": `{"status":"UNRECOGNIZED_SUCCEEDED"}`, "unmatched": `{"status":"STATUS_SUCCEEDED","playlistEditResults":[{}]}`}
		a := mcpLibraryApp(r, func(req *http.Request, body map[string]any) *http.Response {
			if strings.HasSuffix(req.URL.Path, "/browse") {
				browses++
				mcpRequire(rt, body["browseId"] == "VLPLexample", "browse ID %v", body["browseId"])
				return mcpLibraryResponse(mcpOwnerHeader("PRIVATE", "PLexample", "PLexample", false))
			}
			writes++
			mcpRequire(rt, req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/browse/edit_playlist") && body["playlistId"] == "PLexample", "batch endpoint or ID: %v", body)
			actions, _ := body["actions"].([]any)
			mcpRequire(rt, len(actions) == n, "action count = %d, want %d", len(actions), n)
			for i, item := range actions {
				action := item.(map[string]any)
				mcpRequire(rt, len(action) == 3 && action["action"] == "ACTION_ADD_VIDEO" && action["dedupeOption"] == "DEDUPE_OPTION_SKIP" && action["addedVideoId"] == ids[i], "unexpected action %v", action)
			}
			switch scenario {
			case "timeout":
				return nil
			case "refused":
				return mcpLibraryResponse(`{"actions":[{"showEngagementPanelEndpoint":{"identifier":{"tag":"private"}}}]}`)
			case "verified":
				results := make([]string, n)
				for i, id := range ids {
					format := `{"playlistEditVideoSkippedResultData":{"videoId":%q,"reason":"DUPLICATE"}}`
					if mask[i] {
						format = `{"playlistEditVideoAddedResultData":{"videoId":%q}}`
					}
					results[i] = fmt.Sprintf(format, id)
				}
				return mcpLibraryResponse(`{"status":"STATUS_SUCCEEDED","playlistEditResults":[` + strings.Join(results, ",") + `]}`)
			}
			return mcpLibraryResponse(plain[scenario])
		})
		raw, _ := json.Marshal(map[string]any{"playlist_id": "VLPLexample", "video_ids": ids})
		result, err := a.mcpCall(rt.Context(), "playlist_add", raw)
		mcpRequire(rt, browses == 1 && writes == 1, "%d browses, %d writes", browses, writes)
		switch scenario {
		case "verified":
			batch := result.(map[string]any)
			wantAdded := len(slices.DeleteFunc(slices.Clone(mask), func(b bool) bool { return !b }))
			mcpRequire(rt, err == nil && *batch["added_count"].(*int) == wantAdded && *batch["skipped_duplicates"].(*int) == n-wantAdded && batch["submitted_count"] == n, "batch = %v, %v", batch, err)
		case "missing":
			batch := result.(map[string]any)
			mcpRequire(rt, err == nil && batch["added_count"].(*int) == nil && batch["skipped_duplicates"].(*int) == nil, "missing counts: %v, %v", batch, err)
		default:
			part := map[string]string{"partial": "could not be verified", "unknown": "could not be verified", "unmatched": "could not be verified", "timeout": "could not be verified", "refused": "refused"}[scenario]
			mcpRequire(rt, err != nil && strings.Contains(err.Error(), part) && result == nil, "expected %q, got %v and %v", part, result, err)
		}
	})
}

func TestMCPLibraryLongThrottleRecovery(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		retry, calls := rapid.IntRange(301, 900).Draw(rt, "retry"), 0
		a := mcpLibraryApp(r, func(_ *http.Request, _ map[string]any) *http.Response {
			calls++
			if calls == 1 {
				return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {strconv.Itoa(retry)}}, Body: io.NopCloser(strings.NewReader("{}"))}
			}
			return mcpLibraryResponse("{}")
		})
		_, err := mcpLibraryCall(rt, a, "library_list", "{}")
		mcpRequire(rt, err != nil && strings.Contains(err.Error(), "turn AI control off and on") && strings.Contains(err.Error(), fmt.Sprintf("wait %d seconds", retry)), "long throttle: %v", err)
		a.mcpLibrary.pauseUntil, a.mcpLibrary.limits[0] = time.Now().Add(-time.Second), mcpcontrol.Limiter{}
		_, err = mcpLibraryCall(rt, a, "library_list", "{}")
		mcpRequire(rt, errors.Is(err, errMCPLibraryReenable) && calls == 1, "resumed before toggling: %v, %d", err, calls)
		a.reloadSettings([]byte(`{"mcpControl":false}`))
		a.reloadSettings([]byte(`{"mcpControl":true}`))
		_, err = mcpLibraryCall(rt, a, "library_list", "{}")
		mcpRequire(rt, err == nil && calls == 2, "did not resume: %v, %d", err, calls)
	})
}

func TestMCPLibrarySave(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		scenario := rapid.SampledFrom([]string{"save", "already", "mismatch", "wrong-album", "refusal", "unverified"}).Draw(rt, "scenario")
		album, vl := rapid.Bool().Draw(rt, "album"), rapid.Bool().Draw(rt, "vl")
		suffix := rapid.StringOfN(rapid.RuneFrom([]rune("abcdefghijklmnopqrstuvwxyz0123456789")), 1, 10, -1).Draw(rt, "suffix")
		prefix, targetPrefix := "PL", "PL"
		if album {
			prefix, targetPrefix = "MPR", "OLAK5uy_"
		}
		id, inputID, target := prefix+suffix, prefix+suffix, targetPrefix+suffix
		if vl && !album {
			inputID = "VL" + id
		}
		target = map[string]string{"mismatch": "PLwrong", "wrong-album": "MPRwrong", "save": target, "already": target, "refusal": target, "unverified": target}[scenario]
		saved := scenario == "already"
		browses, writes := 0, 0
		a := mcpLibraryApp(r, func(req *http.Request, body map[string]any) *http.Response {
			if strings.HasSuffix(req.URL.Path, "/browse") {
				browses++
				wantBrowse := id
				if !album {
					wantBrowse = "VL" + id
				}
				mcpRequire(rt, body["browseId"] == wantBrowse, "browse ID %v, want %q", body["browseId"], wantBrowse)
				return mcpLibraryResponse(mcpSaveHeader(target, saved || writes > 0 && scenario != "unverified"))
			}
			writes++
			mcpRequire(rt, strings.HasSuffix(req.URL.Path, "/like/like") && body["target"].(map[string]any)["playlistId"] == target, "write endpoint/target: %s %v", req.URL.Path, body["target"])
			if scenario == "refusal" {
				return mcpLibraryResponse(`{"actions":[{"showEngagementPanelEndpoint":{}}]}`)
			}
			return mcpLibraryResponse(`{}`)
		})
		result, err := mcpLibraryCall(rt, a, "library_save", fmt.Sprintf(`{"collection_id":%q}`, inputID))
		want := map[string][2]int{"save": {2, 1}, "already": {1, 0}, "mismatch": {1, 0}, "wrong-album": {1, 0}, "refusal": {1, 1}, "unverified": {2, 1}}[scenario]
		mcpRequire(rt, browses == want[0] && writes == want[1] && a.account.session.Peek() != nil, "browses %d/%d, writes %d/%d", browses, want[0], writes, want[1])
		problem := map[string]string{"mismatch": "matching save target", "wrong-album": "matching save target", "refusal": "refused", "unverified": "could not be verified"}[scenario]
		if problem != "" {
			mcpRequire(rt, err != nil && strings.Contains(err.Error(), problem), "save = %v, %v", result, err)
			return
		}
		mcpRequire(rt, err == nil && result["saved"] == true && result["changed"] == !saved && result["collection_id"] == id, "save = %v, %v", result, err)
	})
}

func mcpPaginate(rt *rapid.T, a *app, tool, idKey string, base map[string]any, limit int) []string {
	cursor, got := "", []string{}
	for step := 0; ; step++ {
		mcpRequire(rt, step <= 60, "pagination did not finish")
		args := maps.Clone(base)
		args["limit"] = limit
		if cursor != "" {
			args["cursor"] = cursor
		}
		raw, _ := json.Marshal(args)
		a.mcpLibrary.limits[0] = mcpcontrol.Limiter{}
		reply, err := mcpLibraryCall(rt, a, tool, string(raw))
		mcpRequire(rt, err == nil && (tool != "collection_tracks" || reply["title"] == "Collection" && reply["collection_id"] == "PLexample" && reply["kind"] == "playlist"), "page %v, %v", reply, err)
		items, _ := reply["items"].([]any)
		mcpRequire(rt, len(items) <= limit, "page has %d items over limit %d", len(items), limit)
		for _, item := range items {
			got = append(got, item.(map[string]string)[idKey])
		}
		more, _ := reply["has_more"].(bool)
		next, _ := reply["next_cursor"].(string)
		mcpRequire(rt, more == (next != "") && (!more || len(next) <= 128 && next != cursor && !strings.HasPrefix(next, "tok")), "bad cursor %q with has_more %v", next, more)
		if !more {
			return got
		}
		cursor = next
	}
}

func TestMCPLibraryPagination(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		kind, limit := rapid.SampledFrom([]string{"playlists", "albums", "all"}).Draw(rt, "kind"), rapid.IntRange(1, 4).Draw(rt, "limit")
		base := make([]string, rapid.IntRange(1, 8).Draw(rt, "base"))
		for i := range base {
			base[i] = fmt.Sprintf("%s%d", rapid.SampledFrom([]string{"MPR", "PL"}).Draw(rt, fmt.Sprintf("prefix%d", i)), i)
		}
		pageCount := rapid.IntRange(1, 4).Draw(rt, "pages")
		pages := make([][]string, pageCount)
		var expected []string
		for p := range pages {
			for range rapid.IntRange(0, 3).Draw(rt, fmt.Sprintf("rows%d", p)) {
				id := base[rapid.IntRange(0, len(base)-1).Draw(rt, "pick")]
				pages[p] = append(pages[p], id)
				idKind := "playlists"
				if strings.HasPrefix(id, "MPR") {
					idKind = "albums"
				}
				if (kind == "all" || kind == idKind) && !slices.Contains(expected, id) {
					expected = append(expected, id)
				}
			}
		}
		calls := 0
		a := mcpLibraryApp(r, func(_ *http.Request, body map[string]any) *http.Response {
			calls++
			token, _ := body["continuation"].(string)
			p, atoiErr := strconv.Atoi("0" + strings.TrimPrefix(token, "tok"))
			mcpRequire(rt, atoiErr == nil && p < pageCount && (p > 0 || token == ""), "unexpected continuation %q", token)
			rows := make([]string, len(pages[p]))
			for i, id := range pages[p] {
				rows[i] = fmt.Sprintf(`{"musicTwoRowItemRenderer":{"title":{"simpleText":%q},"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}}}`, id, id)
			}
			joined := strings.Join(rows, ",")
			if p+1 == pageCount {
				return mcpLibraryResponse(fmt.Sprintf(`{"contents":{"gridRenderer":{"contents":[%s]}}}`, joined))
			}
			return mcpLibraryResponse(fmt.Sprintf(`{"contents":{"gridRenderer":{"contents":[%s],"continuations":[{"nextContinuationData":{"continuation":"tok%d"}}]}}}`, joined, p+1))
		})
		got := mcpPaginate(rt, a, "library_list", "collection_id", map[string]any{"kind": kind}, limit)
		mcpRequire(rt, slices.Equal(got, expected) && calls == pageCount, "pages covered %v, want %v in %d calls for %d pages", got, expected, calls, pageCount)
	})
}

func TestMCPCollectionTrackPagination(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		limit, pageCount := rapid.IntRange(1, 4).Draw(rt, "limit"), rapid.IntRange(1, 4).Draw(rt, "pages")
		pages, styles := make([][]string, pageCount), rapid.SliceOfN(rapid.Bool(), pageCount, pageCount).Draw(rt, "styles")
		var expected []string
		for p := range pages {
			for range rapid.IntRange(0, 3).Draw(rt, fmt.Sprintf("rows%d", p)) {
				id := fmt.Sprintf("%011d", rapid.IntRange(0, 4).Draw(rt, fmt.Sprintf("id%d_%d", p, len(pages[p]))))
				pages[p] = append(pages[p], id)
				expected = append(expected, id)
			}
		}
		row := func(id string) string {
			return fmt.Sprintf(`{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":%q},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Track"}]}}}]}}`, id)
		}
		suggestion := `{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"sssssssssss"},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Suggested"}]}}}]}}`
		buildPage := func(p int) string {
			rows := make([]string, len(pages[p]))
			for i, id := range pages[p] {
				rows[i] = row(id)
			}
			if p == 0 {
				shelf := ""
				if pageCount > 1 {
					shelf = fmt.Sprintf(`,"continuations":[{"nextContinuationData":{"continuation":"tok%d"}}]`, 1)
				}
				return fmt.Sprintf(`{"header":{"musicDetailHeaderRenderer":{"title":{"simpleText":"Collection"}}},"contents":{"sectionListRenderer":{"contents":[{"musicPlaylistShelfRenderer":{"contents":[%s]%s}},{"musicShelfRenderer":{"contents":[%s]}}],"continuations":[{"nextContinuationData":{"continuation":"suggestions-token"}}]}}}`, strings.Join(rows, ","), shelf, suggestion)
			}
			if p+1 < pageCount {
				rows = append(rows, fmt.Sprintf(`{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"tok%d"}}}}`, p+1))
			}
			items := strings.Join(rows, ",")
			if styles[p] {
				return fmt.Sprintf(`{"onResponseReceivedActions":[{"appendContinuationItemsAction":{"targetId":"playlist-suggestions","continuationItems":[%s]}},{"appendContinuationItemsAction":{"continuationItems":[%s]}}]}`, suggestion, items)
			}
			return fmt.Sprintf(`{"continuationContents":{"musicPlaylistShelfContinuation":{"contents":[%s]}}}`, items)
		}
		calls := 0
		a := mcpLibraryApp(r, func(_ *http.Request, body map[string]any) *http.Response {
			calls++
			token, _ := body["continuation"].(string)
			p, atoiErr := strconv.Atoi("0" + strings.TrimPrefix(token, "tok"))
			mcpRequire(rt, atoiErr == nil && p < pageCount && (p > 0 || token == ""), "unexpected continuation %q", token)
			if p == 0 {
				mcpRequire(rt, body["browseId"] == "VLPLexample", "browse ID %v", body["browseId"])
			}
			return mcpLibraryResponse(buildPage(p))
		})
		got := mcpPaginate(rt, a, "collection_tracks", "video_id", map[string]any{"collection_id": "VLPLexample"}, limit)
		mcpRequire(rt, slices.Equal(got, expected) && calls == pageCount, "pages covered %v, want %v in %d calls for %d pages", got, expected, calls, pageCount)
	})
}

func TestMCPLibraryCursors(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, _ *mcpRapidTB) {
		now := time.Unix(rapid.Int64Range(1, 1_000_000).Draw(rt, "now"), 0)
		first, other := &session{accountIndex: 1}, &session{accountIndex: 2}
		next := rapid.StringOfN(rapid.RuneFrom([]rune("abcdefghijklmnopqrstuvwxyz")), 1, 20, -1).Draw(rt, "cursor")
		limit := rapid.IntRange(1, 50).Draw(rt, "limit")
		tool, kind := rapid.SampledFrom([]string{"library_list", "collection_tracks"}).Draw(rt, "tool"), rapid.SampledFrom([]string{"playlists", "albums", "all"}).Draw(rt, "kind")
		collection := ""
		if tool == "collection_tracks" {
			collection = "PLexample"
		}
		input := mcpLibraryInput{tool: tool, Kind: kind, Limit: limit, Cursor: &next, collectionArgument: collection}
		scan := &mcpLibraryCursor{tool: tool, kind: kind, limit: limit, argument: collection, session: first, expires: now.Add(mcpCursorTTL), seenTokens: map[string]bool{}, seenIDs: map[string]bool{}}
		state := mcpLibraryState{cursors: map[string]*mcpLibraryCursor{next: scan}}
		mutation := rapid.SampledFrom([]string{"busy", "session", "tool", "kind", "limit", "argument", "expired", "full", "valid"}).Draw(rt, "mutation")
		use := first
		mutate := map[string]func(){
			"busy": func() { scan.busy = true }, "session": func() { use = other },
			"tool": func() {
				input.tool, input.collectionArgument = "library_list", ""
				if tool == "library_list" {
					input.tool = "collection_tracks"
				}
			},
			"kind":  func() { scan.kind = map[string]string{"playlists": "albums", "albums": "playlists"}[kind] },
			"limit": func() { scan.limit = limit%50 + 1 }, "argument": func() { scan.argument = collection + "x" },
			"expired": func() { scan.expires = now }, "full": func() { scan.pages = 100 },
		}[mutation]
		if mutate != nil {
			mutate()
		}
		got, err := state.openScan(input, use, now)
		if mutation != "valid" {
			mcpRequire(rt, err != nil && (mutation != "busy" || strings.Contains(err.Error(), "already in use")) && (mutation != "full" || errors.Is(err, errMCPLibraryScanLimit)) && (mutation == "busy" || mutation == "full" || errors.Is(err, errMCPLibraryCursor)), "%s cursor: %v", mutation, err)
			return
		}
		mcpRequire(rt, err == nil && got == scan, "valid cursor rejected: %v", err)
		state.scanGeneration = 1
		_, err = state.deliverScan(&mcpLibraryOp{input: input, scan: scan}, &youtube.BrowseResult{})
		mcpRequire(rt, errors.Is(err, errMCPLibraryCursor), "delivery ignored the scan generation: %v", err)
	})
}

func TestMCPLibraryAccessChangesAndSessionRecheck(t *testing.T) {
	cases := [][2]string{{"before", "revoke"}, {"before", "sign out"}, {"preflight", "revoke"}, {"preflight", "sign out"}, {"preflight", "channel"}, {"post", "revoke"}, {"post", "sign out"}, {"post", "channel"}}
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		if rapid.Bool().Draw(rt, "access") {
			c := rapid.SampledFrom(cases).Draw(rt, "case")
			var a *app
			update := map[string]func(){
				"revoke": func() { a.reloadSettings([]byte(`{"mcpControl":false}`)) }, "sign out": func() { a.signOut() },
				"channel": func() {
					next := *a.account.session.Peek()
					next.channel = "test-channel"
					a.useSession(&next, sessionSource{})
				},
			}[c[1]]
			browses, writes := 0, 0
			a = mcpLibraryApp(r, func(req *http.Request, body map[string]any) *http.Response {
				edit := strings.HasSuffix(req.URL.Path, "/browse/edit_playlist")
				if !edit && (!strings.HasSuffix(req.URL.Path, "/browse") || body["browseId"] != "VLPLexample") {
					return mcpLibraryResponse("{}")
				}
				if edit {
					writes++
				} else {
					browses++
				}
				if edit && c[0] == "post" || !edit && c[0] == "preflight" {
					update()
				}
				if edit {
					return mcpLibraryResponse(`{"status":"STATUS_SUCCEEDED"}`)
				}
				return mcpLibraryResponse(mcpOwnerHeader("PRIVATE", "PLexample", "PLexample", false))
			})
			if c[0] == "before" {
				update()
			}
			_, err := mcpLibraryCall(rt, a, "playlist_add", `{"playlist_id":"PLexample","video_ids":["aaaaaaaaaaa"]}`)
			want := map[string][2]int{"before": {0, 0}, "preflight": {1, 0}, "post": {1, 1}}[c[0]]
			mcpRequire(rt, err != nil && (c[0] != "post" || errors.Is(err, errMCPLibraryUnknown)) && browses == want[0] && writes == want[1], "phase %v: err %v, %d/%d, %d/%d", c, err, browses, want[0], writes, want[1])
			_, err = mcpLibraryCall(rt, a, "library_list", "{}")
			mcpRequire(rt, (err == nil) == (c[1] == "channel"), "library access after %s: %v", c[1], err)
			return
		}
		renew := rapid.Bool().Draw(rt, "renew")
		browseCalls, checks, imports := 0, 0, 0
		a := mcpLibraryApp(r, func(_ *http.Request, _ map[string]any) *http.Response {
			browseCalls++
			return &http.Response{StatusCode: http.StatusUnauthorized, Body: io.NopCloser(strings.NewReader("private-diagnostic")), Header: make(http.Header)}
		})
		a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
			return youtube.NewClient(youtube.Options{CookieAuth: auth, APIKey: "test", HTTPClient: &http.Client{Transport: artworkTransport(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/account/account_menu") {
					checks++
					if renew && r.Header.Get("Cookie") == "SAPISID=fresh" {
						return mcpLibraryResponse(`{"activeAccountHeaderRenderer":{"accountName":{"simpleText":"Channel"},"email":{"simpleText":"test@example.test"}}}`), nil
					}
				}
				return mcpLibraryResponse("{}"), nil
			})}})
		}
		a.account.session.Peek().details.Email, a.settings.AccountEmail = "test@example.test", "test@example.test"
		a.settings.SignInSource = ""
		if renew {
			a.settings.SignInSource = "Fake Browser"
		}
		a.account.sources = func() []cookies.Source { return nil }
		if renew {
			a.account.sources = func() []cookies.Source {
				return []cookies.Source{{Label: a.settings.SignInSource, Read: func(context.Context) (string, error) { imports++; return "SAPISID=fresh", nil }}}
			}
		}
		before := a.account.session.Peek()
		_, err := mcpLibraryCall(rt, a, "library_list", "{}")
		mcpRequire(rt, err != nil && !strings.Contains(err.Error(), "private-diagnostic") && browseCalls == 1, "unexpected rejected read: %v", err)
		ok := checks == 1 && a.account.session.Peek() == nil && a.account.expired.Peek() != "" && a.settings.MCPControl
		if renew {
			ok = checks == 2 && imports == 1 && a.account.session.Peek() != nil && a.account.session.Peek() != before && a.settings.MCPControl
		}
		mcpRequire(rt, ok, "session recheck: checks=%d imports=%d renew=%v", checks, imports, renew)
	})
}

func TestMCPLibrarySharedWriteBudget(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		allowed := func(times []time.Time, at time.Time, count int, gap time.Duration) bool {
			recent := slices.DeleteFunc(slices.Clone(times), func(t0 time.Time) bool { return at.Sub(t0) >= time.Minute })
			return len(recent) < count && (gap == 0 || len(recent) == 0 || at.Sub(recent[len(recent)-1]) >= gap)
		}
		gaps := rapid.SliceOfN(rapid.IntRange(0, 20), 1, 8).Draw(rt, "gaps")
		tools := rapid.SliceOfN(rapid.SampledFrom([]string{"playlist_add", "library_save", "playlist_create"}), len(gaps), len(gaps)).Draw(rt, "tools")
		var state mcpLibraryState
		var shared, add, save, create []time.Time
		at := time.Unix(rapid.Int64Range(1, 1_000_000).Draw(rt, "now"), 0)
		for i, gap := range gaps {
			at = at.Add(time.Duration(gap) * time.Second)
			tool := tools[i]
			per := map[string]*[]time.Time{"playlist_add": &add, "library_save": &save, "playlist_create": &create}[tool]
			count, toolGap := map[string]int{"playlist_add": 4, "library_save": 4, "playlist_create": 2}[tool], map[string]time.Duration{"playlist_add": 10 * time.Second, "library_save": 10 * time.Second, "playlist_create": 15 * time.Second}[tool]
			wantOK := allowed(shared, at, 6, 5*time.Second) && allowed(*per, at, count, toolGap)
			err := state.charge(at, tool)
			mcpRequire(rt, (err == nil) == wantOK, "%s after %v: err=%v, want allowed=%v", tool, gaps[:i+1], err, wantOK)
			if wantOK {
				shared, *per = append(shared, at), append(*per, at)
			}
		}
		mcpRequire(rt, state.charge(at.Add(time.Minute), "playlist_add") == nil, "rejected write consumed the budget")
		calls := 0
		a := mcpLibraryApp(r, func(_ *http.Request, _ map[string]any) *http.Response {
			calls++
			return mcpLibraryResponse("{}")
		})
		_, err := mcpLibraryCall(rt, a, "playlist_create", `{"title":"valid"}`)
		mcpRequire(rt, errors.Is(err, errMCPLibraryUnknown), "valid request did not reach transport: %v", err)
		_, err = mcpLibraryCall(rt, a, "library_save", `{"collection_id":"PLexample"}`)
		mcpRequire(rt, err != nil && strings.Contains(err.Error(), "wait") && calls == 1, "write charge failed: %v %d", err, calls)
	})
}

func TestMCPLibraryConcurrentWritesAndSignedOutGate(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		calls := 0
		a := mcpLibraryApp(r, func(_ *http.Request, _ map[string]any) *http.Response {
			calls++
			return mcpLibraryResponse(`{"playlistId":"PLcreated"}`)
		})
		var work func()
		a.run = func(fn func()) { work = fn }
		raw := json.RawMessage(`{"title":"First client"}`)
		first, err := a.startMCPLibrary(rt.Context(), "playlist_create", raw, make(chan struct{}))
		mcpRequire(rt, err == nil && work != nil, "could not schedule first write")
		_, err = mcpLibraryCall(rt, a, "library_save", `{"collection_id":"PLexample"}`)
		mcpRequire(rt, errors.Is(err, errMCPLibraryBusy) && calls == 0, "another client passed the in-flight write guard")
		work()
		result := <-first.result
		mcpRequire(rt, result.err == nil && calls == 1, "scheduled write = %v, requests %d", result.err, calls)
		a.account.session.Set(nil)
		_, err = mcpLibraryCall(rt, a, "library_list", `{}`)
		mcpRequire(rt, errors.Is(err, errMCPLibrarySession) && calls == 1, "signed-out call passed the session guard")
	})
}
