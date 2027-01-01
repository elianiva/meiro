package youtube

import (
	"fmt"
	"strings"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

func TestLibraryTogglesReadTheFirstValidHeaderAndCardToggle(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		toggle := func(t *tear.T, label string) (string, LibraryState) {
			id := tear.SampledFrom([]string{"", "PL1", "VLPL2", "OLAK5uy_a"}).Draw(t, label+"id")
			status := tear.SampledFrom([]string{"LIKE", "INDIFFERENT", "DISLIKE", ""}).Draw(t, label+"status")
			key := tear.SampledFrom([]string{"toggleButtonRenderer", "toggleMenuServiceItemRenderer"}).Draw(t, label+"key")
			toggled, hasToggled := tear.Bool().Draw(t, label+"toggled"), tear.Bool().Draw(t, label+"fixed")
			target := `"videoId":"v"`
			if id != "" {
				target = fmt.Sprintf(`"playlistId":%q`, id)
			}
			extra := ""
			saved := status == "INDIFFERENT"
			if hasToggled {
				extra, saved = fmt.Sprintf(`,"isToggled":%t`, toggled), toggled
			}
			state := LibraryState{}
			if id != "" {
				state = LibraryState{ID: strings.TrimPrefix(id, "VL"), Saved: saved}
			}
			return fmt.Sprintf(`{%q:{"defaultServiceEndpoint":{"likeEndpoint":{"status":%q,"target":{%s}}}%s}}`, key, status, target, extra), state
		}
		headerButtons, cardItems := []string{}, []string{}
		var wantHeader, wantCard LibraryState
		for i := range tear.IntRange(0, 3).Draw(t, "toggles") {
			h, hs := toggle(t, fmt.Sprintf("h%d", i))
			c, cs := toggle(t, fmt.Sprintf("c%d", i))
			headerButtons, cardItems = append(headerButtons, h), append(cardItems, c)
			if wantHeader == (LibraryState{}) && hs != (LibraryState{}) {
				wantHeader = hs
			}
			if wantCard == (LibraryState{}) && cs != (LibraryState{}) {
				wantCard = cs
			}
		}
		hasHeader := tear.Bool().Draw(t, "header")
		header := ""
		if hasHeader {
			header = `"header":{"musicResponsiveHeaderRenderer":{"title":{"runs":[{"text":"T"}]},"buttons":[` + strings.Join(headerButtons, ",") + `]}},`
		}
		if !hasHeader {
			wantHeader = LibraryState{}
		}
		page := fmt.Sprintf(`{%s"contents":{"musicCarouselShelfRenderer":{"contents":[{"musicTwoRowItemRenderer":{"title":{"runs":[{"text":"Card"}]},"menu":{"menuRenderer":{"items":[%s]}}}}]}}}`, header, strings.Join(cardItems, ","))
		got := browseResult(decodeResponse([]byte(page)))
		if len(got.Items) != 1 || got.Library != wantHeader || got.Items[0].InLibrary() != wantCard {
			t.Fatalf("header %+v want %+v; card %+v want %+v, items %d", got.Library, wantHeader, got.Items[0].InLibrary(), wantCard, len(got.Items))
		}
	})
}
