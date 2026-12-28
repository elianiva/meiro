package youtube

import "strings"

// firstMatch returns the first non-zero result of match over the objects of
// root, in document order. A nil object holds nothing.
func firstMatch[T comparable](root any, match func(*jsonObject) T) T {
	var none T
	switch node := root.(type) {
	case []any:
		for _, child := range node {
			if found := firstMatch(child, match); found != none {
				return found
			}
		}
	case *jsonObject:
		if node == nil {
			return none
		}
		if found := match(node); found != none {
			return found
		}
		for _, member := range node.members {
			if found := firstMatch(member.value, match); found != none {
				return found
			}
		}
	}
	return none
}

func findRenderer(root any, rendererName string) *jsonObject {
	return firstMatch(root, func(node *jsonObject) *jsonObject {
		renderer, _ := node.get(rendererName).(*jsonObject)
		return renderer
	})
}

func browseParts(root any, search bool) ([]MusicItem, []MusicSection, MusicItem) {
	var items []MusicItem
	var sections []MusicSection
	var top MusicItem
	seen := make(map[itemIdentity]struct{})
	var walk func(any, *sectionItems)
	walk = func(value any, section *sectionItems) {
		switch node := value.(type) {
		case []any:
			for _, child := range node {
				walk(child, section)
			}
		case *jsonObject:
			for _, member := range node.members {
				if section == nil && !search && isSectionRenderer(member.key) {
					if renderer, ok := member.value.(*jsonObject); ok {
						current := &sectionItems{seen: make(map[itemIdentity]struct{})}
						walk(renderer, current)
						sections = append(sections, MusicSection{
							Title: rendererTitle(renderer), Kind: member.key,
							Items: current.items, ContinuationToken: continuationToken(renderer),
							MoreID: sectionMoreID(member.key, renderer),
						})
						continue
					}
				}
				if item, ok := parseMusicRenderer(member.key, member.value); ok {
					if search && member.key == "musicCardShelfRenderer" {
						if top.Title == "" {
							top = item
						}
					} else {
						appendMusicItem(&items, seen, item)
						if section != nil {
							appendMusicItem(&section.items, section.seen, item)
						}
					}
				}
				walk(member.value, section)
			}
		}
	}
	walk(root, nil)
	return items, sections, top
}

type sectionItems struct {
	items []MusicItem
	seen  map[itemIdentity]struct{}
}

const audioTrackVideoType = "MUSIC_VIDEO_TYPE_ATV"

func parseMusicRenderer(key string, value any) (MusicItem, bool) {
	renderer, ok := value.(*jsonObject)
	if !ok {
		return MusicItem{}, false
	}
	switch key {
	case "musicCardShelfRenderer":
		return parseMusicCardShelf(renderer)
	case "lockupViewModel":
		return parseLockup(renderer)
	}
	kind, ok := rendererKind(key)
	if !ok {
		return MusicItem{}, false
	}
	item := parseMusicItem(kind, renderer)
	if key == "playlistPanelVideoRenderer" {
		if videoType := nestedString(renderer.get("navigationEndpoint"), "musicVideoType"); videoType == "" || videoType == audioTrackVideoType {
			item.Kind = KindTrack
		}
	}
	return item, true
}

func isSectionRenderer(key string) bool {
	switch key {
	case "musicShelfRenderer", "musicShelfContinuation", "musicPlaylistShelfRenderer", "musicPlaylistShelfContinuation", "playlistVideoListRenderer", "playlistVideoListContinuation", "gridRenderer", "gridContinuation", "musicCarouselShelfRenderer", SpeedDialKind:
		return true
	default:
		return false
	}
}

func appendMusicItem(items *[]MusicItem, seen map[itemIdentity]struct{}, item MusicItem) {
	identity := itemIdentity{
		videoID: item.VideoID, browseID: item.BrowseID, playlistID: item.PlaylistID, title: item.Title,
		setVideoID: item.PlaylistSetID,
	}
	if identity == (itemIdentity{}) {
		return
	}
	if _, exists := seen[identity]; exists {
		return
	}
	seen[identity] = struct{}{}
	*items = append(*items, item)
}

type itemIdentity struct {
	videoID, browseID, playlistID, title, setVideoID string
}

// SpeedDialKind is the Kind of the home feed's Speed dial: the songs,
// playlists and artists the account plays most, which YouTube Music sends
// as a grid of lockupViewModel tiles rather than as a carousel shelf.
const SpeedDialKind = "musicGridCarouselShelfViewModel"

// parseLockup reads a lockupViewModel, the tile of Speed dial. It names only
// a title, a picture and what a tap opens or plays: no artist, no duration.
// Its menu links the album and the artist too, so only the tap tells what the
// tile is.
func parseLockup(renderer *jsonObject) (MusicItem, bool) {
	metadata, _ := nestedObject(renderer.get("metadata"), "lockupMetadataViewModel")
	item := MusicItem{Kind: KindMusicItem, Title: rendererText(metadata.get("title"))}
	if item.Title == "" {
		return MusicItem{}, false
	}
	commands, _ := nestedObject(renderer.get("rendererContext"), "commandContext")
	tap, _ := nestedObject(commands.get("onTap"), "innertubeCommand")
	if watch, ok := nestedObject(tap, "watchEndpoint"); ok {
		item.VideoID, _ = watch.get("videoId").(string)
		switch nestedString(watch, "musicVideoType") {
		case "", audioTrackVideoType:
			item.Kind = KindTrack
		case "MUSIC_VIDEO_TYPE_PODCAST_EPISODE":
			item.Kind = KindEpisode
		default:
			item.Kind = KindVideo
		}
	} else if browse, ok := nestedObject(tap, "browseEndpoint"); ok {
		item.BrowseID, _ = browse.get("browseId").(string)
		switch nestedString(browse, "pageType") {
		case "MUSIC_PAGE_TYPE_ARTIST", "MUSIC_PAGE_TYPE_USER_CHANNEL":
			item.Kind = KindArtist
		case "MUSIC_PAGE_TYPE_ALBUM":
			item.Kind = KindAlbum
		case "MUSIC_PAGE_TYPE_PLAYLIST":
			item.Kind = KindPlaylist
		}
	}
	item.ID = item.VideoID
	if item.ID == "" {
		item.ID = item.BrowseID
	}
	if item.ID == "" {
		return MusicItem{}, false
	}
	image, _ := nestedObject(renderer.get("contentImage"), "thumbnailViewModel")
	item.Thumbnail = largestSource(image.get("image"))
	return item, true
}

// largestSource returns the URL of the last of an image's sources, which
// YouTube lists from the smallest up.
func largestSource(image any) string {
	object, _ := image.(*jsonObject)
	sources, _ := object.get("sources").([]any)
	for i := len(sources) - 1; i >= 0; i-- {
		source, _ := sources[i].(*jsonObject)
		if url, _ := source.get("url").(string); url != "" {
			return url
		}
	}
	return ""
}

func parseMusicCardShelf(renderer *jsonObject) (MusicItem, bool) {
	item := MusicItem{Kind: KindMusicItem}
	item.Title = rendererText(renderer.get("title"))
	if item.Title == "" {
		return MusicItem{}, false
	}
	item.Subtitle = rendererText(renderer.get("subtitle"))
	if duration := trailingDuration(item.Subtitle); duration != "" {
		item.Duration = duration
		item.Subtitle = strings.TrimSuffix(item.Subtitle, " • "+duration)
	}
	item.BrowseID, item.VideoID = cardTarget(renderer)
	if item.VideoID == "" {
		item.VideoID = episodeVideoIDFromBrowseID(item.BrowseID)
		if item.VideoID != "" {
			item.Kind = KindEpisode
		}
	}
	item.setCredits(bylineCredits(renderer.get("subtitle")))
	item.setDisplayByline(renderer)
	if item.VideoID != "" && item.Kind != KindEpisode {
		item.Kind = KindVideo
	}
	if item.VideoID != "" {
		item.ID = item.VideoID
	} else {
		item.ID = item.BrowseID
	}
	item.Thumbnail = rendererThumbnail(renderer.get("thumbnail"))
	if item.Thumbnail == "" {
		item.Thumbnail = rendererThumbnail(renderer)
	}
	return item, true
}

func cardTarget(renderer *jsonObject) (browseID, videoID string) {
	for _, value := range []any{renderer.get("title"), renderer.get("onTap")} {
		if browseID == "" {
			browseID = navigationID(value)
		}
		if videoID == "" {
			videoID = nestedString(value, "videoId")
		}
	}
	if browseID == "" && videoID == "" {
		videoID = rendererVideoID(renderer)
	}
	if browseID == "" && videoID == "" {
		browseID = nestedString(renderer.get("subtitle"), "browseId")
	}
	return browseID, videoID
}

func nestedObject(value any, name string) (*jsonObject, bool) {
	object, ok := value.(*jsonObject)
	if !ok {
		return nil, false
	}
	child, ok := object.get(name).(*jsonObject)
	return child, ok
}

func trailingDuration(subtitle string) string {
	for _, part := range strings.Split(subtitle, " • ") {
		if isDurationText(strings.TrimSpace(part)) {
			return strings.TrimSpace(part)
		}
	}
	return ""
}

func rendererKind(key string) (ItemKind, bool) {
	switch key {
	case "musicResponsiveListItemRenderer":
		return KindTrack, true
	case "musicTwoRowItemRenderer":
		return KindMusicItem, true
	case "musicVideoRenderer", "videoRenderer", "playlistVideoRenderer", "playlistPanelVideoRenderer":
		return KindVideo, true
	case "gridPlaylistRenderer":
		return KindPlaylist, true
	case "gridAlbumRenderer":
		return KindAlbum, true
	case "gridArtistRenderer":
		return KindArtist, true
	case "musicMultiRowListItemRenderer":
		return KindEpisode, true
	default:
		return "", false
	}
}

func parseMusicItem(kind ItemKind, renderer *jsonObject) MusicItem {
	item := MusicItem{Kind: kind}
	item.Title = rendererText(renderer.get("title"))
	if item.Title == "" {
		item.Title = rendererText(renderer.get("headline"))
	}
	if item.Title == "" {
		item.Title = rendererColumnText(renderer, "flexColumns", 0)
	}
	item.Subtitle = rendererText(renderer.get("subtitle"))
	if item.Subtitle == "" {
		item.Subtitle = rendererColumnText(renderer, "flexColumns", 1)
	}
	if item.Subtitle == "" {
		item.Subtitle = rendererText(renderer.get("longBylineText"))
		if item.Subtitle == "" {
			item.Subtitle = rendererText(renderer.get("shortBylineText"))
		}
	}
	item.Duration = rendererText(renderer.get("lengthText"))
	if item.Duration == "" {
		item.Duration = rendererColumnText(renderer, "fixedColumns", 0)
	}
	if item.Duration == "" {
		item.Duration = rendererFlexDuration(renderer)
		if item.Duration != "" {
			item.Subtitle = strings.TrimSuffix(item.Subtitle, " • "+item.Duration)
		}
	}
	item.VideoID, _ = renderer.get("videoId").(string)
	if item.VideoID == "" {
		item.VideoID = rendererVideoID(renderer)
	}
	item.BrowseID = navigationID(renderer.get("navigationEndpoint"))
	if item.BrowseID == "" {
		item.BrowseID = navigationID(renderer.get("title"))
	}
	episodeVideoID := episodeVideoIDFromBrowseID(item.BrowseID)
	if item.VideoID == "" {
		item.VideoID = episodeVideoID
	}
	if item.VideoID != "" && (isEpisode(renderer) || episodeVideoID != "") {
		item.Kind = KindEpisode
	}
	if item.Kind == KindEpisode {
		item.Description = strings.Join(strings.Fields(rendererText(renderer.get("description"))), " ")
		item.ProgressPercent = episodeProgress(renderer)
	}
	if length := episodeLength(renderer); length != "" && item.Duration == "" {
		item.Subtitle = strings.TrimPrefix(item.Subtitle+" • "+length, " • ")
	}
	if kind == KindTrack || kind == KindVideo || item.VideoID != "" {
		item.setCredits(rendererCredits(renderer))
	}
	item.setDisplayByline(renderer)
	item.PlaylistID, _ = renderer.get("playlistId").(string)
	item.PlaylistSetID = nestedString(renderer.get("playlistItemData"), "playlistSetVideoId")
	item.Like = likeStatus(renderer)
	item.Library = itemLibraryState(renderer)
	if item.BrowseID == "" && (kind == KindTrack || kind == KindVideo) {
		item.BrowseID = rendererArtistBrowseID(renderer)
	}
	switch {
	case item.VideoID != "":
		item.ID = item.VideoID
	case item.BrowseID != "":
		item.ID = item.BrowseID
	default:
		item.ID = item.PlaylistID
	}
	item.Thumbnail = rendererThumbnail(renderer.get("thumbnail"))
	if item.Thumbnail == "" {
		item.Thumbnail = rendererThumbnail(renderer)
	}
	return item
}

func isEpisode(renderer *jsonObject) bool {
	for _, key := range []string{"navigationEndpoint", "onTap", "overlay"} {
		if nestedString(renderer.get(key), "musicVideoType") == "MUSIC_VIDEO_TYPE_PODCAST_EPISODE" {
			return true
		}
	}
	return false
}

func episodeLength(renderer *jsonObject) string {
	progress, ok := nestedObject(renderer.get("playbackProgress"), "musicPlaybackProgressRenderer")
	if !ok {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(rendererText(progress.get("durationText")), " • "))
}

func episodeProgress(renderer *jsonObject) int {
	progress, ok := nestedObject(renderer.get("playbackProgress"), "musicPlaybackProgressRenderer")
	if !ok {
		return 0
	}
	value, ok := progress.get("playbackProgressPercentage").(float64)
	if !ok {
		return 0
	}
	return min(max(int(value), 0), 100)
}

func rendererText(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	object, ok := value.(*jsonObject)
	if !ok {
		return ""
	}
	if text, ok := object.get("simpleText").(string); ok {
		return text
	}
	// View models, such as Speed dial's, keep their text in content.
	if text, ok := object.get("content").(string); ok {
		return text
	}
	runs, ok := object.get("runs").([]any)
	if !ok {
		return ""
	}
	var builder strings.Builder
	for _, value := range runs {
		if run, ok := value.(*jsonObject); ok {
			if text, ok := run.get("text").(string); ok {
				builder.WriteString(text)
			}
		}
	}
	return builder.String()
}

func rendererColumnText(renderer *jsonObject, columnName string, index int) string {
	columns, ok := renderer.get(columnName).([]any)
	if !ok || index >= len(columns) {
		return ""
	}
	column, ok := columns[index].(*jsonObject)
	if !ok {
		return ""
	}
	for _, key := range []string{"musicResponsiveListItemFlexColumnRenderer", "musicResponsiveListItemFixedColumnRenderer"} {
		if columnRenderer, ok := column.get(key).(*jsonObject); ok {
			return rendererText(columnRenderer.get("text"))
		}
	}
	return ""
}

func rendererVideoID(renderer *jsonObject) string {
	for _, key := range []string{"playlistItemData", "overlay", "flexColumns", "thumbnailOverlay", "navigationEndpoint", "title", "onTap"} {
		value := renderer.get(key)
		if value == nil {
			continue
		}
		if id := nestedString(value, "videoId"); id != "" {
			return id
		}
	}
	return ""
}

func rendererTitle(renderer *jsonObject) string {
	if title := rendererText(renderer.get("title")); title != "" {
		return title
	}
	header, ok := renderer.get("header").(*jsonObject)
	if !ok {
		return ""
	}
	for _, member := range header.members {
		headerRenderer, ok := member.value.(*jsonObject)
		if !ok {
			continue
		}
		if title := rendererText(headerRenderer.get("title")); title != "" {
			return title
		}
		if title := rendererText(headerRenderer.get("headline")); title != "" {
			return title
		}
	}
	return ""
}

func nestedString(value any, name string) string {
	return firstMatch(value, func(node *jsonObject) string {
		text, _ := node.get(name).(string)
		return text
	})
}

func rendererFlexDuration(renderer *jsonObject) string {
	columns, ok := renderer.get("flexColumns").([]any)
	if !ok {
		return ""
	}
	for index := len(columns) - 1; index >= 0; index-- {
		column, ok := columns[index].(*jsonObject)
		if !ok {
			continue
		}
		columnRenderer, ok := column.get("musicResponsiveListItemFlexColumnRenderer").(*jsonObject)
		if !ok {
			continue
		}
		text, ok := columnRenderer.get("text").(*jsonObject)
		if !ok {
			continue
		}
		runs, ok := text.get("runs").([]any)
		if !ok {
			continue
		}
		for runIndex := len(runs) - 1; runIndex >= 0; runIndex-- {
			run, ok := runs[runIndex].(*jsonObject)
			if !ok {
				continue
			}
			if run.has("navigationEndpoint") {
				continue
			}
			if text, _ := run.get("text").(string); isDurationText(text) {
				return text
			}
		}
	}
	return ""
}

func isDurationText(text string) bool {
	parts := strings.Split(text, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return false
	}
	for _, part := range parts {
		if part == "" || len(part) > 2 {
			return false
		}
		for _, digit := range part {
			if digit < '0' || digit > '9' {
				return false
			}
		}
	}
	return true
}

func navigationID(value any) string {
	var result string
	var walk func(any)
	walk = func(current any) {
		if result != "" {
			return
		}
		switch node := current.(type) {
		case []any:
			for _, child := range node {
				walk(child)
			}
		case *jsonObject:
			if node.has("watchEndpoint") {
				return
			}
			for _, name := range []string{"browseId", "playlistId"} {
				if value, ok := node.get(name).(string); ok && value != "" {
					if name == "playlistId" && !isBrowsablePlaylist(value) {
						continue
					}
					result = value
					return
				}
			}
			for _, member := range node.members {
				walk(member.value)
			}
		}
	}
	walk(value)
	return result
}

func rendererThumbnail(value any) string {
	return firstMatch(value, func(node *jsonObject) string {
		if thumbnails, ok := node.get("thumbnails").([]any); ok && len(thumbnails) > 0 {
			if thumbnail, ok := thumbnails[len(thumbnails)-1].(*jsonObject); ok {
				url, _ := thumbnail.get("url").(string)
				return url
			}
		}
		return ""
	})
}

func sectionMoreID(kind string, renderer *jsonObject) string {
	if kind != "musicShelfRenderer" {
		return ""
	}
	id := navigationID(renderer.get("title"))
	if !strings.HasPrefix(id, browsePlaylistPrefix) {
		return ""
	}
	return id
}
