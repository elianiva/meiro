package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

var (
	ErrCollectionWriteRefused = errors.New("YouTube Music refused the request. Check the collection in Meiro or YouTube Music before retrying")
	ErrPrivatePlaylistOwner   = errors.New("the active channel must own the playlist and its privacy must be PRIVATE")
)

// PrivatePlaylistPage checks a fresh, signed-in browse of the destination and
// returns its first track page, so a caller can avoid adding tracks twice.
func (c *Client) PrivatePlaylistPage(ctx context.Context, id string) (*BrowseResult, error) {
	if c.cookieAuth == nil {
		return nil, ErrPrivatePlaylistOwner
	}
	raw, err := c.execute(ctx, "browse", map[string]any{"browseId": browsePlaylistPrefix + id})
	if err != nil {
		return nil, err
	}
	root := decodeResponse(raw)
	if !privatePlaylistOwner(root, id) {
		return nil, ErrPrivatePlaylistOwner
	}
	return collectionTrackPage(root, false, false), nil
}

// Edit access alone is insufficient. The delete command is owner-only and must
// point at the same playlist as the edit header. Privacy must be explicit.
func privatePlaylistOwner(root any, id string) bool {
	editable := editablePlaylistHeader(root)
	edit, _ := nestedObject(editable.get("editHeader"), "musicPlaylistEditHeaderRenderer")
	editID, _ := edit.get("playlistId").(string)
	owner, present := editable.get("isOwner").(bool)
	if id == "" || strings.TrimPrefix(editID, browsePlaylistPrefix) != id || edit.get("privacy") != playlistPrivacy || (present && !owner) ||
		rendererBool(editable.get("isCollaborator")) || rendererBool(edit.get("isCollaborator")) {
		return false
	}
	ownerCommands := 0
	for _, del := range findRenderers(playlistHeaderMenus(editable), "deletePlaylistEndpoint") {
		deleteID, _ := del.get("playlistId").(string)
		if strings.TrimPrefix(deleteID, browsePlaylistPrefix) != id {
			return false
		}
		ownerCommands++
	}
	return ownerCommands == 1
}

// editablePlaylistHeader finds the owner's header. Older responses put it in
// the page header. Current responses put it first in the first tab.
func editablePlaylistHeader(root any) *jsonObject {
	header, _ := nestedObject(root, "header")
	if editable, ok := nestedObject(header, "musicEditablePlaylistDetailHeaderRenderer"); ok {
		return editable
	}
	object, _ := root.(*jsonObject)
	columns, _ := nestedObject(object.get("contents"), "twoColumnBrowseResultsRenderer")
	tabs, _ := columns.get("tabs").([]any)
	if len(tabs) == 0 {
		return nil
	}
	tab, _ := nestedObject(tabs[0], "tabRenderer")
	list, _ := nestedObject(tab.get("content"), "sectionListRenderer")
	sections, _ := list.get("contents").([]any)
	if len(sections) == 0 {
		return nil
	}
	editable, _ := nestedObject(sections[0], "musicEditablePlaylistDetailHeaderRenderer")
	return editable
}

// playlistHeaderDetail returns the visible header inside the editable header.
func playlistHeaderDetail(editable *jsonObject) *jsonObject {
	for _, name := range []string{"musicDetailHeaderRenderer", "musicResponsiveHeaderRenderer"} {
		if detail, ok := nestedObject(editable.get("header"), name); ok {
			return detail
		}
	}
	return nil
}

// playlistHeaderMenus returns the header's own menus: the older menu field
// and the menus in the current button row. Track rows are not included.
func playlistHeaderMenus(editable *jsonObject) []any {
	detail := playlistHeaderDetail(editable)
	menus := []any{}
	if menu, ok := nestedObject(detail.get("menu"), "menuRenderer"); ok {
		menus = append(menus, menu.get("items"))
	}
	buttons, _ := detail.get("buttons").([]any)
	for _, button := range buttons {
		if menu, ok := nestedObject(button, "menuRenderer"); ok {
			menus = append(menus, menu.get("items"))
		}
	}
	return menus
}

// CollectionSaveState reads the collection's own header toggle. Conflicting
// targets or an unknown toggle state cannot establish permission to save.
func (c *Client) CollectionSaveState(ctx context.Context, id string, album bool) (string, LibraryState, error) {
	browseID := id
	if !album {
		browseID = browsePlaylistPrefix + id
	}
	raw, err := c.execute(ctx, "browse", map[string]any{"browseId": browseID})
	if err != nil {
		return "", LibraryState{}, err
	}
	root := decodeResponse(raw)
	title, _ := pageHeading(root)
	header, _ := nestedObject(root, "header")
	if header == nil {
		header = responsiveBrowseHeader(root)
	}
	if header == nil {
		return title, LibraryState{}, nil
	}
	var state LibraryState
	for _, name := range libraryToggles {
		for _, toggle := range findRenderers(header, name) {
			var target [2]string
			var defaultStatus string
			for index, name := range []string{"defaultServiceEndpoint", "toggledServiceEndpoint"} {
				like, _ := nestedObject(toggle.get(name), "likeEndpoint")
				endpoint, _ := nestedObject(like, "target")
				target[index], _ = endpoint.get("playlistId").(string)
				target[index] = strings.TrimPrefix(target[index], browsePlaylistPrefix)
				if index == 0 {
					defaultStatus, _ = like.get("status").(string)
				}
			}
			if target[0] == "" && target[1] == "" {
				continue
			}
			if target[0] != "" && target[1] != "" && target[0] != target[1] {
				return title, LibraryState{}, nil
			}
			if _, explicit := toggle.get("isToggled").(bool); !explicit && defaultStatus != "LIKE" && defaultStatus != "INDIFFERENT" {
				return title, LibraryState{}, nil
			}
			candidate, _ := libraryToggle(toggle)
			if state.ID != "" && state != candidate {
				return title, LibraryState{}, nil
			}
			state = candidate
		}
	}
	return title, state, nil
}

func findRenderers(root any, name string) []*jsonObject {
	var renderers []*jsonObject
	var walk func(any)
	walk = func(value any) {
		switch node := value.(type) {
		case []any:
			for _, child := range node {
				walk(child)
			}
		case *jsonObject:
			if node == nil {
				return
			}
			if renderer, ok := nestedObject(node, name); ok {
				renderers = append(renderers, renderer)
			}
			for _, member := range node.members {
				walk(member.value)
			}
		}
	}
	walk(root)
	return renderers
}

type PlaylistBatchResult struct {
	Added      *int
	Duplicates *int
}

// playlistBatchPayload is the request shape to verify in a live mixed batch.
func playlistBatchPayload(id string, videos []string) map[string]any {
	actions := make([]map[string]string, 0, len(videos))
	for _, video := range videos {
		actions = append(actions, map[string]string{
			"action": "ACTION_ADD_VIDEO", "addedVideoId": video, "dedupeOption": "DEDUPE_OPTION_SKIP",
		})
	}
	return map[string]any{"playlistId": id, "actions": actions}
}

func (c *Client) AddPlaylistBatch(ctx context.Context, id string, videos []string) (PlaylistBatchResult, error) {
	if c.cookieAuth == nil {
		return PlaylistBatchResult{}, ErrPrivatePlaylistOwner
	}
	raw, err := c.execute(ctx, "browse/edit_playlist", playlistBatchPayload(id, videos))
	if err != nil {
		return PlaylistBatchResult{}, err
	}
	return playlistBatchResult(raw, videos)
}

func collectionWriteRefused(raw json.RawMessage) bool {
	root, _ := decodeResponse(raw).(*jsonObject)
	return root.has("error") || findRenderer(root.get("actions"), "showEngagementPanelEndpoint") != nil
}

func playlistBatchResult(raw json.RawMessage, videos []string) (PlaylistBatchResult, error) {
	if collectionWriteRefused(raw) {
		return PlaylistBatchResult{}, ErrCollectionWriteRefused
	}
	var reply struct {
		Status  string `json:"status"`
		Results []struct {
			Added *struct {
				VideoID string `json:"videoId"`
			} `json:"playlistEditVideoAddedResultData"`
			Skipped *struct {
				VideoID string `json:"videoId"`
				Reason  string `json:"reason"`
			} `json:"playlistEditVideoSkippedResultData"`
		} `json:"playlistEditResults"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil || reply.Status != "STATUS_SUCCEEDED" {
		return PlaylistBatchResult{}, errors.New("the playlist edit outcome could not be verified")
	}
	seen := make(map[string]bool, len(videos))
	added, skipped := 0, 0
	for _, row := range reply.Results {
		var id string
		switch {
		case row.Added != nil && row.Skipped == nil:
			id = row.Added.VideoID
			added++
		case row.Skipped != nil && row.Added == nil && row.Skipped.Reason == "DUPLICATE":
			id = row.Skipped.VideoID
			skipped++
		default:
			return PlaylistBatchResult{}, errors.New("the playlist edit reported an unknown item outcome")
		}
		if !slices.Contains(videos, id) || seen[id] {
			return PlaylistBatchResult{}, errors.New("the playlist edit did not identify item outcomes uniquely")
		}
		seen[id] = true
	}
	if len(seen) != len(videos) {
		return PlaylistBatchResult{}, nil
	}
	return PlaylistBatchResult{Added: &added, Duplicates: &skipped}, nil
}

// CollectionTrackPage reads only the primary track shelf or its appended page.
// Unlike the general browse parser, it keeps duplicate track occurrences.
func (c *Client) CollectionTrackPage(ctx context.Context, id, token string, album bool) (*BrowseResult, error) {
	payload := map[string]any{"browseId": id}
	if !album {
		payload["browseId"] = browsePlaylistPrefix + id
	}
	if token != "" {
		payload = map[string]any{"continuation": token}
	}
	raw, err := c.executeAs(ctx, musicClient, token == "", "browse", payload)
	if err != nil {
		return nil, err
	}
	return collectionTrackPage(decodeResponse(raw), album, token != ""), nil
}

func collectionTrackPage(root any, album, more bool) *BrowseResult {
	title, _ := pageHeading(root)
	if title == "" && !album {
		title = rendererText(playlistHeaderDetail(editablePlaylistHeader(root)).get("title"))
	}
	page := &BrowseResult{Title: title}
	object, _ := root.(*jsonObject)
	shelves := []string{"musicPlaylistShelfRenderer", "playlistVideoListRenderer"}
	if more {
		shelves = []string{"musicPlaylistShelfContinuation", "playlistVideoListContinuation"}
	}
	if album {
		shelves = []string{"musicShelfRenderer"}
		if more {
			shelves = []string{"musicShelfContinuation"}
		}
	}
	parent := object.get("contents")
	if more {
		parent = object.get("continuationContents")
		if parent == nil {
			parent = object.get("contents")
		}
	}
	for _, name := range shelves {
		if shelf := findRenderer(parent, name); shelf != nil {
			rows, _ := shelf.get("contents").([]any)
			page.Items = collectionTrackRows(rows)
			page.ContinuationToken = continuationToken(shelf)
			return page
		}
	}
	if more {
		actions, _ := object.get("onResponseReceivedActions").([]any)
		for _, action := range actions {
			appendItems, _ := nestedObject(action, "appendContinuationItemsAction")
			target, _ := appendItems.get("targetId").(string)
			target = strings.ToLower(target)
			if strings.Contains(target, "suggest") || strings.Contains(target, "recommend") {
				continue
			}
			rows, _ := appendItems.get("continuationItems").([]any)
			if len(rows) == 0 || findRenderer(rows, "musicCarouselShelfRenderer") != nil ||
				findRenderer(rows, "musicShelfRenderer") != nil {
				continue
			}
			page.Items = collectionTrackRows(rows)
			if last, ok := nestedObject(rows[len(rows)-1], "continuationItemRenderer"); ok {
				page.ContinuationToken = continuationToken(last)
			}
			break
		}
	}
	return page
}

func collectionTrackRows(rows []any) []MusicItem {
	items := make([]MusicItem, 0, len(rows))
	for _, value := range rows {
		row, _ := value.(*jsonObject)
		if row == nil {
			continue
		}
		for _, member := range row.members {
			switch member.key {
			case "musicResponsiveListItemRenderer", "playlistVideoRenderer", "playlistPanelVideoRenderer":
				if item, _, ok := parseMusicRenderer(member.key, member.value); ok && item.VideoID != "" && item.Kind != KindEpisode {
					items = append(items, item)
				}
			}
		}
	}
	return items
}
