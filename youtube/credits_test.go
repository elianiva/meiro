package youtube

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestCreditsComeFromLinkedArtistAndAlbumRuns(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		runs, artists, album := []string{}, []string{}, ""
		for range rapid.IntRange(0, 6).Draw(t, "runs") {
			kind := rapid.SampledFrom([]string{"artist", "album", "unlinked", "other"}).Draw(t, "kind")
			text := rapid.StringMatching(`[A-Za-z0-9 &•]{0,8}`).Draw(t, "text")
			id := map[string]string{"artist": "UC" + rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "id"), "album": "MPR" + rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "id"), "other": "VL" + rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "id"), "unlinked": ""}[kind]
			endpoint := ""
			if id != "" {
				endpoint = fmt.Sprintf(`,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}`, id)
			}
			runs = append(runs, fmt.Sprintf(`{"text":%q%s}`, text, endpoint))
			trimmed := strings.TrimSpace(text)
			if trimmed != "" && kind == "artist" {
				artists = append(artists, trimmed)
			}
			if trimmed != "" && kind == "album" && album == "" {
				album = trimmed
			}
		}
		renderer := decodeResponse([]byte(fmt.Sprintf(`{"flexColumns":[{},{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[%s]}}}]}`, strings.Join(runs, ",")))).(*jsonObject)
		gotArtists, gotAlbum := rendererCredits(renderer)
		item := MusicItem{}
		item.setCredits(gotArtists, gotAlbum)
		wantArtists := strings.Join(artists, ", ")
		wantArtist := strings.Split(wantArtists, ", ")[0]
		if !slices.Equal(gotArtists, artists) || gotAlbum != album || item.Artist != wantArtist || item.Artists != wantArtists || item.Album != album {
			t.Fatalf("runs = %v: got artists %q album %q item %+v, want artists %q album %q", runs, gotArtists, gotAlbum, item, artists, album)
		}
	})
}

func TestPanelBylineKeepsLinkedPartsAndPrimaryArtist(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		runs, artists, wantParts, album, firstArtistID := []string{}, []string{}, []BylinePart{}, "", ""
		for range rapid.IntRange(0, 6).Draw(t, "runs") {
			kind := rapid.SampledFrom([]string{"artist", "album", "unlinked", "other"}).Draw(t, "kind")
			text := rapid.StringMatching(`[A-Za-z0-9 &•]{0,8}`).Draw(t, "text")
			id := map[string]string{"artist": "UC" + rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "id"), "album": "MPR" + rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "id"), "other": "VL" + rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "id"), "unlinked": ""}[kind]
			endpoint := ""
			if id != "" {
				endpoint = fmt.Sprintf(`,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}`, id)
			}
			runs = append(runs, fmt.Sprintf(`{"text":%q%s}`, text, endpoint))
			trimmed := strings.TrimSpace(text)
			if trimmed != "" && kind == "artist" {
				artists = append(artists, trimmed)
			}
			if trimmed != "" && kind == "album" && album == "" {
				album = trimmed
			}
			if kind == "artist" && firstArtistID == "" {
				firstArtistID = id
			}
			browseID := ""
			if kind == "artist" || kind == "album" {
				browseID = id
			}
			if text != "" {
				wantParts = append(wantParts, BylinePart{Text: text, BrowseID: browseID})
			}
		}
		video := "vid" + rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "video")
		page := fmt.Sprintf(`{"videoId":%q,"title":{"runs":[{"text":"Title"}]},"longBylineText":{"runs":[%s]}}`, video, strings.Join(runs, ","))
		item, _, _ := parseMusicRenderer("playlistPanelVideoRenderer", decodeResponse([]byte(page)).(*jsonObject))
		wantAlbum := ""
		if len(artists) > 0 {
			wantAlbum = album
		}
		wantArtists := strings.Join(artists, ", ")
		wantArtist := strings.Split(wantArtists, ", ")[0]
		firstOpen := slices.IndexFunc(wantParts, func(p BylinePart) bool { return p.Target().Opens() })
		if firstOpen > 0 && wantParts[firstOpen].Target().Kind == TargetArtist {
			wantParts = wantParts[firstOpen:]
		}
		hasOpen := slices.ContainsFunc(wantParts, func(part BylinePart) bool { return part.Target().Opens() })
		if item.Artist != wantArtist || item.Artists != wantArtists || item.Album != wantAlbum || (item.Byline != nil) != hasOpen || item.ArtistID() != firstArtistID {
			t.Fatalf("runs = %v: item %+v, want artist %q artists %q album %q byline=%t id %q", runs, item, wantArtist, wantArtists, wantAlbum, hasOpen, firstArtistID)
		}
		if gotParts := item.PlayerByline(); hasOpen && !slices.Equal(gotParts, wantParts) {
			t.Fatalf("runs = %v: byline %+v, want %+v (subtitle %q)", runs, gotParts, wantParts, item.Subtitle)
		}
		primaryName := ""
		if firstArtistID != "" {
			primaryName = wantArtist
		}
		if id, name := item.PrimaryArtist(); id != firstArtistID || name != primaryName {
			t.Fatalf("runs = %v: PrimaryArtist = %q %q, want %q %q", runs, id, name, firstArtistID, primaryName)
		}
	})
}

func TestFlexColumnsKeepSeparateArtistAndAlbumPartsAndRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		suffix := rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "suffix")
		artistName, artistID, albumName, albumID := "Artist"+suffix, "UC"+suffix, "Album"+suffix, "MPR"+suffix
		prefix := ""
		if rapid.Bool().Draw(t, "prefix") {
			prefix = `{"text":"Song • "},`
		}
		cols := []string{
			`{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Title"}]}}}`,
			fmt.Sprintf(`{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[%s{"text":%q,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}}]}}}`, prefix, artistName, artistID),
		}
		wantParts, hasAlbum := []BylinePart{{Text: artistName, BrowseID: artistID}}, rapid.Bool().Draw(t, "album")
		album := ""
		if hasAlbum {
			cols = append(cols, fmt.Sprintf(`{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":%q,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}}]}}}`, albumName, albumID))
			wantParts = append(wantParts, BylinePart{Text: " • "}, BylinePart{Text: albumName, BrowseID: albumID})
			album = albumName
		}
		row := fmt.Sprintf(`{"playlistItemData":{"videoId":%q},"lengthText":{"simpleText":"3:42"},"flexColumns":[%s]}`, "song"+suffix, strings.Join(cols, ","))
		item := parseMusicItem(KindTrack, decodeResponse([]byte(row)).(*jsonObject))
		data, _ := json.Marshal(item)
		var restored MusicItem
		_ = json.Unmarshal(data, &restored)
		if item.Subtitle != artistName || item.Album != album || item.Duration != "3:42" || !slices.Equal(item.PlayerByline(), wantParts) || !slices.Equal(restored.PlayerByline(), wantParts) {
			t.Fatalf("item %+v byline %+v restored %+v, want byline %+v", item, item.PlayerByline(), restored.PlayerByline(), wantParts)
		}
	})
}

func TestCardBylineStripsDurationAndLinksOnlyCredits(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		suffix := rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "suffix")
		title, video, band, bandID, plays := "Title"+suffix, "song"+suffix, "Band"+suffix, "UC"+suffix, "496M plays"
		page := fmt.Sprintf(`{"title":{"runs":[{"text":%q,"navigationEndpoint":{"watchEndpoint":{"videoId":%q}}}]},"subtitle":{"runs":[{"text":"Song • "},{"text":%q,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}},{"text":" • "},{"text":%q,"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}},{"text":" • 3:42"}]}}`, title, video, band, bandID, plays, "VL"+suffix)
		item, ok := parseMusicCardShelf(decodeResponse([]byte(page)).(*jsonObject))
		if !ok || item.Subtitle != band+" • "+plays || item.Artist != band || item.Duration != "3:42" || item.VideoID != video || !slices.Equal(item.PlayerByline(), []BylinePart{{Text: band, BrowseID: bandID}, {Text: " • "}, {Text: plays}}) {
			t.Fatalf("card = %+v byline %+v", item, item.PlayerByline())
		}
	})
}

func TestRowSubtitleCreditsOnlyPlayableItems(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		kind, album, suffix := rapid.SampledFrom([]ItemKind{KindVideo, KindMusicItem}).Draw(t, "kind"), rapid.Bool().Draw(t, "album"), rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "suffix")
		source := fmt.Sprintf(`"navigationEndpoint":{"watchEndpoint":{"videoId":%q}}`, "vid"+suffix)
		if album {
			source = fmt.Sprintf(`"navigationEndpoint":{"browseEndpoint":{"browseId":%q}}`, "MPR"+suffix)
		}
		renderer := fmt.Sprintf(`{"title":{"runs":[{"text":"Cover"}]},"subtitle":{"runs":[{"text":"Song"},{"text":" • "},{"text":"Singer","navigationEndpoint":{"browseEndpoint":{"browseId":"UCsinger"}}}]},%s}`, source)
		item := parseMusicItem(kind, decodeResponse([]byte(renderer)).(*jsonObject))
		wantArtist := "Singer"
		if album && kind == KindMusicItem {
			wantArtist = ""
		}
		if item.Artist != wantArtist || item.Artists != wantArtist || item.Subtitle != "Singer" {
			t.Fatalf("kind=%s album=%t: item %+v, want artist %q", kind, album, item, wantArtist)
		}
	})
}

func TestLegacyPlayerBylineLinksOnlyUnambiguousCredit(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		suffix, mode := rapid.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "suffix"), rapid.SampledFrom([]string{"plain", "first", "ambiguous"}).Draw(t, "mode")
		band, id := "Band"+suffix, "UC"+suffix
		subtitle := map[string]string{"plain": "Song • " + band + " • 2020", "first": band + " • 2020", "ambiguous": "Song • " + band + " • " + band}[mode]
		want := map[string][]BylinePart{"plain": {{Text: band, BrowseID: id}, {Text: " • "}, {Text: "2020"}}, "first": {{Text: band, BrowseID: id}, {Text: " • "}, {Text: "2020"}}, "ambiguous": {{Text: subtitle}}}[mode]
		item := MusicItem{VideoID: "song" + suffix, BrowseID: id, Artist: band, Subtitle: subtitle}
		if !slices.Equal(item.PlayerByline(), want) || (mode == "ambiguous" && slices.ContainsFunc(item.PlayerByline(), func(p BylinePart) bool { return p.Target().Opens() })) {
			t.Fatalf("mode=%s subtitle=%q byline=%+v, want %+v", mode, subtitle, item.PlayerByline(), want)
		}
	})
}
