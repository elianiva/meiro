package youtube

import (
	"context"
	"errors"
	"strings"
)

type Subscription struct {
	ChannelID  string
	Subscribed bool
}

func (c *Client) Subscribe(ctx context.Context, channelID string) error {
	return c.writeSubscription(ctx, "Subscribe", "subscription/subscribe", channelID)
}

func (c *Client) Unsubscribe(ctx context.Context, channelID string) error {
	return c.writeSubscription(ctx, "Unsubscribe", "subscription/unsubscribe", channelID)
}

func (c *Client) writeSubscription(ctx context.Context, name, endpoint, channelID string) error {
	if c.cookieAuth == nil {
		return errors.New("youtube: " + name + " requires cookie authentication")
	}
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return errors.New("youtube: " + name + " needs an artist")
	}
	raw, err := c.execute(ctx, endpoint, map[string]any{"channelIds": []string{channelID}})
	if err != nil {
		return err
	}
	return writeFailure(endpoint, raw)
}

func headerSubscription(root any) Subscription {
	object, ok := root.(*jsonObject)
	if !ok {
		return Subscription{}
	}
	return firstMatch(object.get("header"), func(node *jsonObject) Subscription {
		button, _ := node.get("subscribeButtonRenderer").(*jsonObject)
		if id, _ := button.get("channelId").(string); id != "" {
			return Subscription{ChannelID: id, Subscribed: rendererBool(button.get("subscribed"))}
		}
		return Subscription{}
	})
}
