package cookies

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/elianiva/meiro/internal/ytdlp"
)

type devtools struct {
	ws   *wsConn
	next int
}

type devtoolsCookie struct {
	Name    string  `json:"name"`
	Value   string  `json:"value"`
	Domain  string  `json:"domain"`
	Path    string  `json:"path"`
	Expires float64 `json:"expires"`
}

func (d *devtools) call(ctx context.Context, method string, result any) error {
	defer d.ws.limit(ctx)()
	d.next++
	id := d.next
	request, _ := json.Marshal(map[string]any{"id": id, "method": method})
	if err := d.ws.writeText(request); err != nil {
		return err
	}
	for {
		raw, err := d.ws.readMessage()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		var reply struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &reply) != nil || reply.ID != id {
			continue
		}
		if reply.Error != nil {
			return fmt.Errorf("browser: %s: %s", method, reply.Error.Message)
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(reply.Result, result)
	}
}

func (d *devtools) cookies(ctx context.Context) ([]devtoolsCookie, error) {
	var out struct {
		Cookies []devtoolsCookie `json:"cookies"`
	}
	if err := d.call(ctx, "Storage.getCookies", &out); err != nil {
		return nil, err
	}
	return out.Cookies, nil
}

func (d *devtools) closeBrowser(ctx context.Context) {
	_ = d.call(ctx, "Browser.close", nil)
}

func youtubeHeader(all []devtoolsCookie, now time.Time) string {
	var header ytdlp.CookieHeader
	for _, c := range all {
		isSessionCookie := c.Expires <= 0
		if !isSessionCookie && time.Unix(int64(c.Expires), 0).Before(now) {
			continue
		}
		header.Add(c.Domain, c.Path, c.Name, c.Value)
	}
	return header.String()
}
