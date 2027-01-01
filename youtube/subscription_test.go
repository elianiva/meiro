package youtube

import (
	"fmt"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

func TestHeaderSubscriptionReadsOnlyTheHeaderButton(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		channel, subscribed, where := tear.StringMatching(`[A-Za-z0-9]{0,8}`).Draw(t, "channel"), tear.Bool().Draw(t, "subscribed"), tear.SampledFrom([]string{"header", "contents", "none"}).Draw(t, "where")
		body := map[string]string{"header": `{"header":{"musicImmersiveHeaderRenderer":{"subscriptionButton":` + fmt.Sprintf(`{"subscribeButtonRenderer":{"subscribed":%t,"channelId":%q}}`, subscribed, channel) + `}}}`, "contents": `{"contents":` + fmt.Sprintf(`{"subscribeButtonRenderer":{"subscribed":%t,"channelId":%q}}`, subscribed, channel) + `}`, "none": `{"header":{"musicImmersiveHeaderRenderer":{"title":{"runs":[{"text":"A"}]}}}}`}[where]
		want := Subscription{}
		if where == "header" && channel != "" {
			want = Subscription{ChannelID: channel, Subscribed: subscribed}
		}
		if got := browseResult(decodeResponse([]byte(body))).Subscription; got != want {
			t.Fatalf("%s %q %t: got %+v, want %+v", where, channel, subscribed, got, want)
		}
	})
}
