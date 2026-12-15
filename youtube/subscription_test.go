package youtube

import (
	"fmt"
	"testing"

	"pgregory.net/rapid"
)

func TestHeaderSubscriptionReadsOnlyTheHeaderButton(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		channel, subscribed, where := rapid.StringMatching(`[A-Za-z0-9]{0,8}`).Draw(t, "channel"), rapid.Bool().Draw(t, "subscribed"), rapid.SampledFrom([]string{"header", "contents", "none"}).Draw(t, "where")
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
