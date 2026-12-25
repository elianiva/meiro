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
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"pgregory.net/rapid"

	"github.com/elianiva/meiro/internal/mcpcontrol"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/youtube"
)

func mcpPlaybackApp(t testing.TB) (*app, *resolved) {
	a, res := playbackApp(t)
	a.settings.MCPControl = true
	return a, res
}

var mcpTestCalls = map[string]string{
	"now_playing": `{}`, "queue_list": `{"offset":1,"limit":2}`, "search": `{"query":"song","kind":"all"}`, "playback": `{"action":"toggle"}`,
	"play_now": `{"video_id":"9cHbvRUALrc"}`, "queue_add": `{"position":"end","video_ids":["9cHbvRUALrc"]}`, "queue_move": `{"index":0,"to":1}`, "queue_remove": `{"index":0}`,
	"queue_clear": `{"confirm":true}`, "seek": `{"seconds":1}`, "set_repeat": `{"mode":1}`, "set_shuffle": `{"enabled":true}`, "set_volume": `{"volume":0}`, "like": `{"rating":"like"}`,
	"start_radio": `{}`, "library_list": `{}`, "collection_tracks": `{"collection_id":"PLexample"}`, "playlist_create": `{"title":"Example"}`,
	"playlist_add": `{"playlist_id":"PLexample","video_ids":["aaaaaaaaaaa"]}`, "library_save": `{"collection_id":"PLexample"}`,
}

func isType[T any](v any) bool { _, ok := v.(T); return ok }

var mcpTestAlphabet = []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_")

type mcpTestTool struct {
	Name         string
	InputSchema  mcpTestSchema `json:"inputSchema"`
	OutputSchema mcpTestSchema `json:"outputSchema"`
}

func mcpTestCatalog(t testing.TB) []mcpTestTool {
	var out strings.Builder
	err := mcpcontrol.Bridge(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}`), &out, "test")
	must(t, err == nil, "%v", err)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var listed struct{ Result struct{ Tools []mcpTestTool } }
	must(t, json.Unmarshal([]byte(lines[len(lines)-1]), &listed) == nil, "decode tool list")
	must(t, len(listed.Result.Tools) == len(mcpTestCalls), "tool catalog and cases differ")
	return listed.Result.Tools
}

type mcpTestSchema struct {
	Type       string
	Required   []string
	Properties map[string]mcpTestSchema
	Items      *mcpTestSchema
	AnyOf      []mcpTestSchema
}

func (s mcpTestSchema) check(t rapid.TB, path string, v any) {
	if len(s.AnyOf) > 0 {
		alt := s.AnyOf[0]
		if v == nil && len(s.AnyOf) > 1 {
			alt = s.AnyOf[1]
		}
		s = alt
	}
	if s.Type == "object" {
		d, ok := v.(map[string]any)
		must(t, ok, "%s: expected object, got %#v", path, v)
		for _, key := range s.Required {
			_, has := d[key]
			must(t, has, "%s missing %s", path, key)
		}
		for key, field := range d {
			child, has := s.Properties[key]
			must(t, has, "%s unexpected field %s", path, key)
			child.check(t, path+"."+key, field)
		}
		return
	}
	if s.Type == "array" {
		d, ok := v.([]any)
		must(t, ok && s.Items != nil, "%s: expected array, got %#v", path, v)
		for _, field := range d {
			s.Items.check(t, path+"[]", field)
		}
		return
	}
	ok := map[string]bool{"null": v == nil, "string": isType[string](v), "boolean": isType[bool](v), "number": isType[float64](v)}[s.Type]
	if s.Type == "integer" {
		d, is := v.(float64)
		ok = is && d == float64(int(d))
	}
	must(t, ok, "%s: expected %s, got %#v", path, s.Type, v)
}

func (r *rootUIRapidTB) schemaApp(tool string) *app {
	a, _ := mcpPlaybackApp(r)
	signIn(r, a)
	q := tracks("aaaaaaaaaaa", "bbbbbbbbbbb", "ccccccccccc")
	if tool != "queue_add" {
		a.queue.edit(func(d *queueData) { d.items, d.index = q, 1 })
		a.current.Set(q[1])
		if tool == "seek" {
			a.playFrom(q[1], q, 1, youtube.UpNextOptions{}, "test")
		}
	}
	setMCPLibraryTransport(r, a, func(req *http.Request, _ map[string]any) *http.Response {
		body := mcpOwnerHeader("PRIVATE", "PLexample", "PLexample", false)
		if tool == "library_save" {
			body = mcpSaveHeader("PLexample", true)
		}
		switch {
		case strings.HasSuffix(req.URL.Path, "/playlist/create"):
			body = `{"playlistId":"PLexample"}`
		case strings.HasSuffix(req.URL.Path, "/browse/edit_playlist"):
			body = `{"status":"STATUS_SUCCEEDED"}`
		}
		return mcpLibraryResponse(body)
	})
	return a
}

func TestMCPCatalogAndSchemas(t *testing.T) {
	tools := mcpTestCatalog(t)
	rootUICheck(t, func(rt *rapid.T, r *rootUIRapidTB) {
		tool := rapid.SampledFrom(tools).Draw(rt, "tool")
		base := mcpTestCalls[tool.Name]
		off := newTestApp(r)
		_, err := off.mcpCall(rt.Context(), tool.Name, json.RawMessage(base))
		must(rt, errors.Is(err, errMCPDisabled), "%s with gate off: %v", tool.Name, err)
		a := r.schemaApp(tool.Name)
		value, err := a.mcpCall(rt.Context(), tool.Name, json.RawMessage(base))
		must(rt, err == nil && (tool.Name != "queue_add" || value.(mcpState).Track.VideoID == "9cHbvRUALrc"), "%s %s: %v %+v", tool.Name, base, err, value)
		rawOut, _ := json.Marshal(value)
		var actual any
		_ = json.Unmarshal(rawOut, &actual)
		tool.OutputSchema.check(rt, tool.Name, actual)
		var args map[string]any
		_ = json.Unmarshal([]byte(base), &args)
		keys := slices.Sorted(maps.Keys(tool.InputSchema.Properties))
		mutation := rapid.IntRange(0, 2).Draw(rt, "mutation")
		if mutation == 1 && len(tool.InputSchema.Required) == 0 || mutation == 2 && len(keys) == 0 {
			mutation = 0
		}
		switch mutation {
		case 0:
			args["bogus"] = true
		case 1:
			delete(args, rapid.SampledFrom(tool.InputSchema.Required).Draw(rt, "required"))
		case 2:
			key := rapid.SampledFrom(keys).Draw(rt, "key")
			if tool.InputSchema.Properties[key].Type == "string" {
				args[key] = 12
			} else {
				args[key] = "text"
			}
		}
		rawInvalid, _ := json.Marshal(args)
		_, err = a.mcpCall(rt.Context(), tool.Name, rawInvalid)
		must(rt, err != nil, "%s accepted %s", tool.Name, rawInvalid)
		_, err = a.mcpCall(rt.Context(), "queue_add", json.RawMessage(`{"video_ids":["short"],"position":"end"}`))
		must(rt, err != nil, "accepted short video ID")
	})
}

func TestMCPBudgets(t *testing.T) {
	rootUICheck(t, func(rt *rapid.T, r *rootUIRapidTB) {
		at := time.Unix(rapid.Int64Range(1, 1_000_000).Draw(rt, "now"), 0)
		for _, network := range []bool{false, true} {
			a := newTestApp(r)
			count, gap := 120, time.Duration(0)
			if network {
				count, gap = 20, 2*time.Second
			}
			for i := range count {
				must(rt, a.mcpCommandLimit(at.Add(time.Duration(i)*gap), network) == nil, "step %d rejected", i)
			}
			last := at.Add(time.Duration(count-1) * gap)
			must(rt, a.mcpCommandLimit(last, network) != nil && a.mcpCommandLimit(last.Add(time.Minute), network) == nil, "budget did not close and recover")
		}
	})
}

func TestMCPQueue(t *testing.T) {
	rootUICheck(t, func(rt *rapid.T, r *rootUIRapidTB) {
		a := newTestApp(r)
		a.settings.MCPControl, a.settings.AutoPlay = true, false
		call := func(name string, raw json.RawMessage) any {
			value, err := a.mcpCall(rt.Context(), name, raw)
			must(rt, err == nil, "%s: %v", name, err)
			return value
		}
		if rapid.Bool().Draw(rt, "duplicates") {
			items := tracks("duplicate", "current copy", "tail", "upcoming")
			items[1].VideoID = items[0].VideoID
			a.queue.replace(items[1], items, 1, "test")
			state := call("queue_move", json.RawMessage(`{"index":2,"to":0}`)).(mcpState)
			must(rt, state.Index == 2 && a.queue.current().Title == items[1].Title, "move detached current: %+v", state)
			state = call("queue_remove", json.RawMessage(`{"index":0}`)).(mcpState)
			must(rt, state.Index == 1 && state.Total == 3, "remove: %+v", state)
			_, err := a.mcpCall(rt.Context(), "queue_clear", nil)
			must(rt, err != nil && a.queue.len() == 3, "queue changed without confirmation: %v", err)
			state = call("queue_clear", json.RawMessage(`{"confirm":true}`)).(mcpState)
			must(rt, state.Index == 1 && state.Total == 2, "clear: %+v", state)
			return
		}
		pos := rapid.SampledFrom([]string{"next", "end"}).Draw(rt, "pos")
		page := call("queue_list", json.RawMessage(`{}`)).(mcpPage)
		must(rt, page.Total == 0 && page.Index == -1 && page.RecommendationsStart == -1 && len(page.Items) == 0, "empty queue: %+v", page)
		base, manual := tracks("base0", "base1", "base2", "base3"), 2
		a.queue.replace(base[0], base, 0, "test")
		a.current.Set(base[0])
		a.queue.edit(func(d *queueData) { d.recStart = manual })
		for _, item := range base[manual:] {
			a.queue.edit(func(d *queueData) { d.generated[item.VideoID] = struct{}{} })
		}
		addCount := rapid.IntRange(1, 5).Draw(rt, "add")
		addIDs, added := make([]string, addCount), make([]youtube.MusicItem, addCount)
		for i := range addIDs {
			addIDs[i] = fmt.Sprintf("a%010d", i)
			added[i] = youtube.MusicItem{VideoID: addIDs[i], Title: "Track " + addIDs[i]}
		}
		rawAdd, _ := json.Marshal(map[string]any{"video_ids": addIDs, "position": pos})
		state := call("queue_add", rawAdd).(mcpState)
		insertAt := manual
		if pos == "next" {
			insertAt = 1
		}
		expected := slices.Insert(slices.Clone(base), insertAt, added...)
		must(rt, state.Index == 0 && state.Total == len(expected) && state.Track.VideoID == base[0].VideoID, "queue_add state: %+v", state)
		pageSize := rapid.IntRange(1, 6).Draw(rt, "page")
		var seen []string
		for at := 0; at < len(expected); at += pageSize {
			raw, _ := json.Marshal(map[string]int{"offset": at, "limit": pageSize})
			page := call("queue_list", raw).(mcpPage)
			var got []string
			for _, item := range page.Items {
				got = append(got, item.VideoID)
			}
			must(rt, page.Total == len(expected) && page.Offset == at && page.Index == 0 && page.RecommendationsStart == manual+addCount && slices.Equal(got, ids(expected[at:min(at+pageSize, len(expected))])), "page at %d: %+v", at, page)
			seen = append(seen, got...)
		}
		must(rt, slices.Equal(seen, ids(expected)), "pages %v, want %v", seen, ids(expected))
	})
}

func TestMCPExplicitTrack(t *testing.T) {
	rootUICheck(t, func(rt *rapid.T, r *rootUIRapidTB) {
		mode := rapid.SampledFrom([]string{"reuse", "excluded", "disliked"}).Draw(rt, "mode")
		id := rapid.StringOfN(rapid.RuneFrom(mcpTestAlphabet), 11, 11, -1).Draw(rt, "id")
		item := youtube.MusicItem{VideoID: id, Title: "Track " + id, Artists: "Artist", Duration: "3:04"}
		a, resolver := mcpPlaybackApp(r)
		if mode == "disliked" {
			item.Title, item.Like = "Disliked "+id, youtube.Disliked
			a.settings.AutoSkipDisliked = true
			items := tracks("current", "next")
			a.play(items[0], items)
			a.cacheMCPSearchResults([]youtube.MusicItem{item})
			_, err := a.mcpCall(rt.Context(), "play_now", fmt.Appendf(nil, `{"video_id":%q}`, id))
			must(rt, err == nil && a.current.Peek().VideoID == id && a.queue.index() == 1 && resolver.asked(id), "explicit play of %q: %v", id, err)
			return
		}
		seed := tracks("seed")[0]
		a.play(seed, []youtube.MusicItem{seed})
		if mode == "excluded" {
			a.settings.ExcludeAIGenerated = true
			item.AIDisclosure = youtube.AIAlteredOrGenerated
		}
		a.cacheMCPSearchResults([]youtube.MusicItem{item})
		_, err := a.mcpCall(rt.Context(), "queue_add", fmt.Appendf(nil, `{"video_ids":[%q],"position":"end"}`, id))
		if mode == "excluded" {
			must(rt, err != nil && strings.Contains(err.Error(), "excluded") && a.mcpAdd.AllowAfter(time.Now(), 30, 0, 30) == 0, "excluded add: %v", err)
			return
		}
		got, cached := a.queue.at(1), a.mcpTrackByID(id)
		must(rt, err == nil && got.Title == item.Title && got.Artists == item.Artists && got.Duration == item.Duration && cached.Title == item.Title && cached.Artists == item.Artists && cached.Duration == item.Duration, "metadata lost: %+v %+v %v", got, cached, err)
	})
}

func TestMCPSetupPreservesLaunchArguments(t *testing.T) {
	rootUICheck(t, func(rt *rapid.T, _ *rootUIRapidTB) {
		executable := rapid.StringOfN(rapid.RuneFrom([]rune(`abcXYZ 09\'+-`)), 1, 30, -1).Draw(rt, "executable")
		platform := rapid.SampledFrom([]string{"linux", "darwin", "windows"}).Draw(rt, "platform")
		flatpak := rapid.SampledFrom([]string{"", "com.elianiva.meiro", "org.example.App"}).Draw(rt, "flatpak")
		appImage := rapid.SampledFrom([]string{"", "/opt/app/Meiro.AppImage", "relative.AppImage"}).Draw(rt, "appimage")
		launch := mcpLaunchFor(executable, platform, flatpak, appImage)
		want := mcpLaunch{executable, []string{"--mcp"}}
		if platform == "linux" && flatpak == "com.elianiva.meiro" {
			want = mcpLaunch{"flatpak", []string{"run", "--command=meiro", flatpak, "--mcp"}}
		} else if platform == "linux" && strings.HasPrefix(appImage, "/") {
			want.Command = appImage
		}
		must(rt, launch.Command == want.Command && slices.Equal(launch.Args, want.Args), "launch for %q: %+v, want %+v", executable, launch, want)
		config := launch.config()
		must(rt, strings.Contains(config, fmt.Sprintf("%q", launch.Command)) && strings.Contains(config, "--mcp") && strings.Contains(launch.setupPrompt(), config) && strings.Contains(launch.setupPrompt(), "reload MCP servers or start a new session"), "config or setup prompt lost launch arguments: %s", config)
	})
}

func TestMCPSettingsShowSetupAndListenerFailure(t *testing.T) {
	rootUICheck(t, func(rt *rapid.T, r *rootUIRapidTB) {
		failure := "err-" + rapid.StringOfN(rapid.RuneFrom([]rune("abcdefghijklmnopqrstuvwxyz0123456789 ")), 1, 24, -1).Draw(rt, "failure")
		a := signedInApp(r)
		a.router.Push("/settings")
		a.settings.MCPControl, a.saver.Path = true, t.TempDir()+"/settings.json"
		a.mcpError = failure
		tester := ui.NewTester(a.view, 1200, 1200)
		must(rt, tester.Click("Search settings") == nil, "settings search unavailable")
		tester.Type("mcp")
		visible := strings.Join(tester.Texts(), "\n")
		must(rt, strings.Contains(visible, failure) && !strings.Contains(visible, "Copy JSON config") && !tester.HasText("Allow library and playlist access"), "unexpected MCP settings: %s", visible)
		must(rt, tester.Click("Copy setup prompt") == nil && strings.Contains(tester.Clipboard(), "Connect my running Meiro"), "setup prompt unavailable")
		must(rt, tester.Click("Advanced") == nil && tester.Click("Copy JSON config") == nil && strings.Contains(tester.Clipboard(), "mcpServers"), "manual config unavailable")
		must(rt, tester.Click("Allow AI control") == nil && !a.settings.MCPControl && !a.mcpAdvanced, "switch did not disable AI control")
		a.saver.Wait()
		must(rt, !settings.Load(a.saver.Path).MCPControl, "AI control setting was not persisted")
	})
}

func TestMCPSnapshotAndThreadCancellation(t *testing.T) {
	rootUICheck(t, func(rt *rapid.T, r *rootUIRapidTB) {
		a := newTestApp(r)
		mode := rapid.SampledFrom([]string{"loading", "stopped", "cancel", "close"}).Draw(rt, "mode")
		switch mode {
		case "loading":
			a.stream.cancel = func() {}
			must(rt, a.mcpSnapshot().Status == "loading", "busy snapshot: %+v", a.mcpSnapshot())
		case "stopped":
			snapshot, err := a.waitForMCPSnapshot(rt.Context())
			must(rt, err == nil && snapshot.Status == "stopped", "settled snapshot: %+v %v", snapshot, err)
		default:
			ctx, cancel := context.WithCancel(rt.Context())
			defer cancel()
			map[string]func(){"cancel": cancel, "close": a.stopTicking}[mode]()
			ran := false
			_, err := onMCPThread(ctx, a, func() bool { ran = true; return true })
			must(rt, !ran && errors.Is(err, map[string]error{"cancel": context.Canceled, "close": errMCPClosing}[mode]), "%s: got %v", mode, err)
		}
	})
}

func TestMCPSearchKindsAndAccess(t *testing.T) {
	kinds := []struct{ kind, params, id, page string }{
		{"songs", youtube.SearchSongsParams, "", ""},
		{"all", "", "", ""},
		{"albums", youtube.SearchAlbumsParams, "MPReb_ex", "ALBUM"},
		{"playlists", youtube.SearchPlaylistsParams, "VLPL_ex", "PLAYLIST"},
		{"artists", youtube.SearchArtistsParams, "UCex", "ARTIST"},
	}
	rootUICheck(t, func(rt *rapid.T, r *rootUIRapidTB) {
		a := newTestApp(r)
		a.settings.MCPControl = true
		k := rapid.SampledFrom(kinds).Draw(rt, "kind")
		a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			var payload struct{ Params string }
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
				return nil, fmt.Errorf("search params %+v: %w", payload, err)
			} else if payload.Params != k.params {
				return nil, fmt.Errorf("search params %+v, want %q", payload, k.params)
			}
			body := searchFilteredResponse
			if k.page != "" {
				body = fmt.Sprintf(`{"contents":{"musicShelfRenderer":{"contents":[{"musicResponsiveListItemRenderer":{"navigationEndpoint":{"browseEndpoint":{"browseId":%q,"browseEndpointContextSupportedConfigs":{"browseEndpointContextMusicConfig":{"pageType":%q}}}},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Result"}]}}},{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Description"}]}}}]}}]}}}`, k.id, "MUSIC_PAGE_TYPE_"+k.page)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		})}})
		result, err := a.mcpCall(rt.Context(), "search", fmt.Appendf(nil, `{"kind":%q,"query":"test"}`, k.kind))
		items := result.(mcpItems).Items
		_, cached := a.mcpSearchCache.Get(k.id)
		must(rt, err == nil && len(items) > 0 && (k.id == "" && items[0].CollectionID == "" || k.id != "" && items[0].CollectionID == k.id && items[0].VideoID == "" && items[0].Subtitle != "" && cached), "search %s: %+v %v", k.kind, items, err)
	})
}

func TestMCPStateAndPlaybackActions(t *testing.T) {
	rootUICheck(t, func(rt *rapid.T, r *rootUIRapidTB) {
		volume, mode := rapid.IntRange(0, 100).Draw(rt, "volume"), rapid.IntRange(0, 2).Draw(rt, "mode")
		action := rapid.SampledFrom([]string{"play", "toggle", "next", "previous"}).Draw(rt, "action")
		position := time.Duration(rapid.IntRange(0, 5).Draw(rt, "position")) * time.Second
		a, _ := mcpPlaybackApp(r)
		call := func(name string, raw json.RawMessage) mcpState {
			value, err := a.mcpCall(rt.Context(), name, raw)
			must(rt, err == nil, "%s: %v", name, err)
			return value.(mcpState)
		}
		vol, state := call("set_volume", fmt.Appendf(nil, `{"volume":%d}`, volume)), call("set_repeat", fmt.Appendf(nil, `{"mode":%d}`, mode))
		_, err := a.mcpCall(rt.Context(), "seek", json.RawMessage(`{"seconds":0}`))
		must(rt, vol.Volume == float64(volume) && a.settings.Volume == float64(volume) && state.Repeat == repeatMode(mode) && err != nil && strings.Contains(err.Error(), "start playback"), "state tools: %+v %+v %v", vol, state, err)
		q := tracks("earlier", "current", "next")
		a.playFrom(q[1], q, 1, youtube.UpNextOptions{}, "test")
		a.player.Pause()
		a.player.Seek(position)
		state = call("playback", fmt.Appendf(nil, `{"action":%q}`, action))
		want := 1
		if action == "next" {
			want = 2
		}
		if action == "previous" && position <= 3*time.Second {
			want = 0
		}
		must(rt, state.Index == want && state.Track.VideoID == q[want].VideoID && (action != "previous" || want != 1 || state.Position <= 1), "%s at %v: %+v, want index %d", action, position, state, want)
	})
}

func TestMCPLikeAndRadio(t *testing.T) {
	rootUICheck(t, func(rt *rapid.T, r *rootUIRapidTB) {
		steps := rapid.SliceOfN(rapid.SampledFrom([]string{"like", "dislike", "none"}), 1, 5).Draw(rt, "ratings")
		signedOut, _ := mcpPlaybackApp(r)
		_, err := signedOut.mcpCall(rt.Context(), "like", json.RawMessage(`{"rating":"like"}`))
		must(rt, err != nil && strings.Contains(err.Error(), "sign in to Meiro"), "signed-out rating: %v", err)
		seed := youtube.MusicItem{VideoID: "9cHbvRUALrc", Title: "Seed"}
		resetFakes()
		signed := signedInApp(r)
		signed.settings.MCPControl = true
		signed.current.Set(seed)
		signed.queue.edit(func(d *queueData) { d.items = []youtube.MusicItem{seed} })
		checkRating := func(want string) {
			state, e1 := signed.mcpCall(rt.Context(), "now_playing", nil)
			page, e2 := signed.mcpCall(rt.Context(), "queue_list", nil)
			must(rt, e1 == nil && e2 == nil && state.(mcpState).Track.Rating == want && page.(mcpPage).Items[0].Rating == want, "ratings want %q: %v %v %v %v", want, state, page, e1, e2)
		}
		checkRating("unknown")
		statuses := map[string]youtube.LikeStatus{"like": youtube.Liked, "dislike": youtube.Disliked, "none": youtube.Indifferent}
		for _, rating := range steps {
			result, err := signed.mcpCall(rt.Context(), "like", fmt.Appendf(nil, `{"rating":%q}`, rating))
			must(rt, err == nil && result == (mcpRating{seed.VideoID, rating}), "rating %s: %v %v", rating, result, err)
			checkRating(rating)
		}
		must(rt, likeWrites.Load() == int32(len(steps)) && signed.current.Peek().Like == statuses[steps[len(steps)-1]], "rating writes: %d, status %v", likeWrites.Load(), signed.current.Peek().Like)
	})
}
