package youtube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

func TestAIDisclosureTrustsOnlyThePrimaryBadge(t *testing.T) {
	// Each text says whether it marks a track as AI.
	labels := map[string]bool{"AI": true, " ai ": true, "AI generated": false, "": false}
	accessLabels := map[string]bool{"AI: made with AI": true, "ai: made with AI": true, "Album: AI": false, "AI made": false, "Other": false, "": false}
	tear.Check(t, func(t *tear.T) {
		marked := false
		badges := []string{`{"metadataBadgeRenderer":{"label":"AI"}}`}
		for range tear.IntRange(0, 3).Draw(t, "badges") {
			icon := tear.SampledFrom([]string{"INFO", "OTHER", ""}).Draw(t, "icon")
			label := tear.SampledFrom(slices.Sorted(maps.Keys(labels))).Draw(t, "label")
			access := tear.SampledFrom(slices.Sorted(maps.Keys(accessLabels))).Draw(t, "access")
			hit := icon == "INFO" && (labels[label] || accessLabels[access])
			marked = marked || hit
			badges = append(badges, fmt.Sprintf(`{"metadataBadgeRenderer":{"icon":{"iconType":%q},"label":%q,"accessibilityData":{"label":%q}}}`, icon, label, access))
		}
		related := `"videoRenderer":{"badges":[{"metadataBadgeRenderer":{"icon":{"iconType":"INFO"},"label":"AI"}}]}`
		hasPrimary := tear.Bool().Draw(t, "primary")
		body := `{` + related + `}`
		if hasPrimary {
			body = `{"contents":[{"videoPrimaryInfoRenderer":{"title":{"runs":[{"text":"AI Generated"}]},"badges":[` + strings.Join(badges, ",") + `]}}],` + related + `}`
		}
		want := AIUnknown
		if hasPrimary {
			want = AINone
			if marked {
				want = AIAlteredOrGenerated
			}
		}
		if got := aiDisclosure(decodeResponse([]byte(body))); got != want {
			t.Fatalf("primary=%t marked=%t related card: got %d, want %d (%s)", hasPrimary, marked, got, want, body)
		}
	})
}

func TestAIDisclosureAsksTheWebWatchPage(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		video := tear.StringMatching(`[A-Za-z0-9_-]{1,8}`).Draw(t, "video")
		blank := tear.Bool().Draw(t, "blank")
		input := video
		if blank {
			input = "  "
		}
		called, path := 0, ""
		asked := map[string]any{}
		client := NewClient(Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			called++
			path = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&asked)
			body := `{"videoPrimaryInfoRenderer":{"badges":[{"metadataBadgeRenderer":{"icon":{"iconType":"INFO"},"label":"AI"}}]}}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		status, err := client.AIDisclosure(context.Background(), input)
		if (blank && (err == nil || called != 0)) || (!blank && (err != nil || called != 1 || path != "/youtubei/v1/next" || status != AIAlteredOrGenerated || asked["videoId"] != video || asked["isAudioOnly"] != nil || !strings.Contains(fmt.Sprint(asked["context"]), "clientName:WEB "))) {
			t.Fatalf("blank=%t input=%q called=%d path=%q status=%d asked=%+v err=%v", blank, input, called, path, status, asked, err)
		}
	})
}
