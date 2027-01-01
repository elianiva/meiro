package youtube

import (
	"fmt"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

func TestArtistSongShelvesKeepOnlyTheListTheirTitleOpens(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		kind := tear.SampledFrom([]string{"musicShelfRenderer", "musicCarouselShelfRenderer", "playlistVideoListRenderer"}).Draw(t, "kind")
		target := tear.StringMatching(`(VL|MPR|UC)?[A-Za-z0-9]{0,6}`).Draw(t, "target")
		title := fmt.Sprintf(`{"runs":[{"text":"S","navigationEndpoint":{"browseEndpoint":{"browseId":%q}}}]}`, target)
		section := fmt.Sprintf(`{%q:{"title":%s,"header":{"musicCarouselShelfBasicHeaderRenderer":{"title":%s}},"contents":[]}}`, kind, title, title)
		page := fmt.Sprintf(`{"contents":{"sectionListRenderer":{"contents":[%s]}}}`, section)
		got := browseResult(decodeResponse([]byte(page))).Sections
		want := ""
		if kind == "musicShelfRenderer" && len(target) > 1 && target[:2] == "VL" {
			want = target
		}
		if len(got) != 1 || got[0].Kind != kind || got[0].MoreID != want {
			t.Fatalf("%s title %q: sections %+v, want MoreID %q", kind, target, got, want)
		}
	})
}
