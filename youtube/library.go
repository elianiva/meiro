package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

func (item MusicItem) InLibrary() LibraryState {
	if item.Library == nil {
		return LibraryState{}
	}
	return *item.Library
}

type LibraryState struct {
	ID    string
	Saved bool
}

func (c *Client) AddToLibrary(ctx context.Context, playlistID string) error {
	return c.writeLibrary(ctx, "AddToLibrary", playlistID, true)
}

func (c *Client) RemoveFromLibrary(ctx context.Context, playlistID string) error {
	return c.writeLibrary(ctx, "RemoveFromLibrary", playlistID, false)
}

func (c *Client) writeLibrary(ctx context.Context, name, playlistID string, save bool) error {
	if c.cookieAuth == nil {
		return errors.New("youtube: " + name + " requires cookie authentication")
	}
	playlistID = strings.TrimPrefix(strings.TrimSpace(playlistID), browsePlaylistPrefix)
	if playlistID == "" {
		return errors.New("youtube: " + name + " needs a playlist")
	}
	return c.rate(ctx, map[string]any{"playlistId": playlistID}, save)
}

func headerLibraryState(root any) LibraryState {
	object, ok := root.(*jsonObject)
	if !ok {
		return LibraryState{}
	}
	var walk func(any) (LibraryState, bool)
	walk = func(value any) (LibraryState, bool) {
		switch node := value.(type) {
		case []any:
			for _, child := range node {
				if state, ok := walk(child); ok {
					return state, true
				}
			}
		case *jsonObject:
			for _, key := range libraryToggles {
				if toggle, ok := node.get(key).(*jsonObject); ok {
					if state, ok := libraryToggle(toggle); ok {
						return state, true
					}
				}
			}
			for _, member := range node.members {
				if state, ok := walk(member.value); ok {
					return state, true
				}
			}
		}
		return LibraryState{}, false
	}
	state, _ := walk(object.get("header"))
	return state
}

func itemLibraryState(renderer *jsonObject) *LibraryState {
	menu, _ := renderer.get("menu").(*jsonObject)
	menuRenderer, _ := menu.get("menuRenderer").(*jsonObject)
	for _, list := range []string{"topLevelButtons", "items"} {
		entries, _ := menuRenderer.get(list).([]any)
		for _, entry := range entries {
			object, _ := entry.(*jsonObject)
			for _, key := range libraryToggles {
				if toggle, ok := object.get(key).(*jsonObject); ok {
					if state, ok := libraryToggle(toggle); ok {
						return &state
					}
				}
			}
		}
	}
	return nil
}

var libraryToggles = [...]string{"toggleButtonRenderer", "toggleMenuServiceItemRenderer"}

func libraryToggle(toggle *jsonObject) (LibraryState, bool) {
	endpoint := func(name string) (id, status string) {
		like, _ := toggle.get(name).(*jsonObject)
		like, _ = like.get("likeEndpoint").(*jsonObject)
		target, _ := like.get("target").(*jsonObject)
		id, _ = target.get("playlistId").(string)
		status, _ = like.get("status").(string)
		return id, status
	}
	id, status := endpoint("defaultServiceEndpoint")
	if id == "" {
		id, _ = endpoint("toggledServiceEndpoint")
	}
	if id == "" {
		return LibraryState{}, false
	}
	saved := status == "INDIFFERENT"
	if toggle.has("isToggled") {
		saved = rendererBool(toggle.get("isToggled"))
	}
	return LibraryState{ID: strings.TrimPrefix(id, browsePlaylistPrefix), Saved: saved}, true
}

// SongLibrary is whether a song is in the account's library, as its menu
// says, and the tokens that put it there and take it out. YouTube Music keeps
// a song in the library apart from its like: the menu's "Save to library"
// writes a feedback token, not a rating.
type SongLibrary struct {
	Saved bool
	// Add and Remove are the feedback tokens of the two writes. The menu
	// gives both whatever the song's state, and they do not change with it.
	Add, Remove string
}

// SaveSongToLibrary puts a song in the account's library, or takes it out,
// without touching its like. token is the feedback token the song's menu gave
// for that write.
func (c *Client) SaveSongToLibrary(ctx context.Context, token string) error {
	if c.cookieAuth == nil {
		return errors.New("youtube: SaveSongToLibrary requires cookie authentication")
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("youtube: SaveSongToLibrary needs a feedback token")
	}
	const endpoint = "feedback"
	raw, err := c.execute(ctx, endpoint, map[string]any{"feedbackTokens": []string{token}})
	if err != nil {
		return err
	}
	if err := writeFailure(endpoint, raw); err != nil {
		return err
	}
	var response struct {
		FeedbackResponses []struct {
			IsProcessed bool `json:"isProcessed"`
		} `json:"feedbackResponses"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return fmt.Errorf("youtube: decode %s response: %w", endpoint, err)
	}
	if len(response.FeedbackResponses) == 0 || !response.FeedbackResponses[0].IsProcessed {
		return errors.New("youtube: " + endpoint + " was not processed")
	}
	return nil
}

// itemSongLibrary reads the library toggle of a song's menu: the menu item
// whose endpoints are feedback tokens and whose icon is a bookmark. The icon
// names the write on offer: an empty bookmark saves, a filled one removes.
// Newer pages always show the empty bookmark and say the state with
// isToggled instead. It is nil for an item with no such toggle: anything seen
// signed out, and anything that is not a song.
func itemSongLibrary(renderer *jsonObject) *SongLibrary {
	menu, _ := renderer.get("menu").(*jsonObject)
	menuRenderer, _ := menu.get("menuRenderer").(*jsonObject)
	entries, _ := menuRenderer.get("items").([]any)
	for _, entry := range entries {
		object, _ := entry.(*jsonObject)
		toggle, ok := object.get("toggleMenuServiceItemRenderer").(*jsonObject)
		if !ok {
			continue
		}
		token := func(name string) string {
			endpoint, _ := toggle.get(name).(*jsonObject)
			feedback, _ := endpoint.get("feedbackEndpoint").(*jsonObject)
			value, _ := feedback.get("feedbackToken").(string)
			return value
		}
		icon := nestedString(toggle.get("defaultIcon"), "iconType")
		toggled := toggle.has("isToggled") && rendererBool(toggle.get("isToggled"))
		var state SongLibrary
		switch icon {
		case "BOOKMARK_BORDER", "LIBRARY_ADD":
			state = SongLibrary{Saved: toggled, Add: token("defaultServiceEndpoint"), Remove: token("toggledServiceEndpoint")}
		case "BOOKMARK", "LIBRARY_SAVED", "LIBRARY_REMOVE":
			state = SongLibrary{Saved: true, Add: token("toggledServiceEndpoint"), Remove: token("defaultServiceEndpoint")}
		default:
			continue
		}
		if state.Add == "" || state.Remove == "" {
			continue
		}
		return &state
	}
	return nil
}
