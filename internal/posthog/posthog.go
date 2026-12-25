package posthog

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"time"
)

const DefaultEndpoint = "https://us.i.posthog.com/i/v0/e/"

const (
	disableGeoIP        = true
	createPersonProfile = false
)

const Timeout = 10 * time.Second

type Client struct {
	Key string
}

type capture struct {
	APIKey     string         `json:"api_key"`
	Event      string         `json:"event"`
	DistinctID string         `json:"distinct_id"`
	Properties map[string]any `json:"properties"`
}

func (c *Client) Capture(event string, properties map[string]any) error {
	props := map[string]any{
		"$lib":                    "meiro",
		"$geoip_disable":          disableGeoIP,
		"$process_person_profile": createPersonProfile,
	}
	maps.Copy(props, properties)
	body, err := json.Marshal(capture{APIKey: c.Key, Event: event, DistinctID: rand.Text(), Properties: props})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, DefaultEndpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		reply, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return fmt.Errorf("posthog: %s answered %s: %s", event, response.Status, strings.TrimSpace(string(reply)))
	}
	_, _ = io.Copy(io.Discard, response.Body)
	return nil
}
