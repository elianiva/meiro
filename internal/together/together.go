// Package together talks to a listen-together server (the worker in
// together/): the host creates a room and sends what it plays, and listeners
// join the room with its code and receive it.
package together

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/websocket"
)

type Track struct {
	VideoID string `json:"videoId"`
	Title   string `json:"title"`
	Artists string `json:"artists"`
}

// MaxQueue is the most upcoming tracks a room shares.
const MaxQueue = 50

// Playback is what the host plays and what comes next. Position is in
// seconds. Queue must not be nil: the server rejects a playback without one.
type Playback struct {
	Track    *Track  `json:"track"`
	Queue    []Track `json:"queue"`
	Playing  bool    `json:"playing"`
	Position float64 `json:"position"`
}

// Message is what the room sends: "state" carries Playback, "listeners" carries
// Count, and "ended" means the host ended the room.
type Message struct {
	Type string `json:"type"`
	Playback
	Count int `json:"count"`
}

type Room struct {
	Code  string `json:"code"`
	Token string `json:"token"`
}

var codePattern = regexp.MustCompile(`^[A-HJ-NP-Z2-9]{6}$`)

// NormalizeCode returns the code in upper case without spaces, or false when it
// cannot be a room code.
func NormalizeCode(code string) (string, bool) {
	code = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), " ", ""))
	return code, codePattern.MatchString(code)
}

func base(server string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(server), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("enter the server address, starting with https://")
	}
	return u, nil
}

// Create opens a new room on the server.
func Create(ctx context.Context, client *http.Client, server string) (Room, error) {
	u, err := base(server)
	if err != nil {
		return Room{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String()+"/rooms", http.NoBody)
	if err != nil {
		return Room{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		return Room{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Room{}, serverError(response)
	}
	var room Room
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<10)).Decode(&room); err != nil {
		return Room{}, fmt.Errorf("read the new room: %w", err)
	}
	if _, ok := NormalizeCode(room.Code); !ok || room.Token == "" {
		return Room{}, errors.New("the server returned a room without a code")
	}
	return room, nil
}

func serverError(response *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(response.Body, 200))
	if text := strings.TrimSpace(string(body)); text != "" {
		return errors.New(text)
	}
	return fmt.Errorf("the server answered %s", response.Status)
}

type Conn struct {
	ws      *websocket.Conn
	pending chan Playback
	done    chan struct{}
}

// Join connects to a room. Pass the token from Create to join as the host;
// a listener passes an empty token.
func Join(ctx context.Context, server, code, token string) (*Conn, error) {
	u, err := base(server)
	if err != nil {
		return nil, err
	}
	origin := u.String()
	u.Scheme = map[string]string{"http": "ws", "https": "wss"}[u.Scheme]
	u.Path += "/rooms/" + url.PathEscape(code)
	if token != "" {
		u.RawQuery = url.Values{"token": {token}}.Encode()
	}
	config, err := websocket.NewConfig(u.String(), origin)
	if err != nil {
		return nil, err
	}
	ws, err := config.DialContext(ctx)
	if err != nil {
		return nil, joinError(err)
	}
	return &Conn{ws: ws, pending: make(chan Playback, 1), done: make(chan struct{})}, nil
}

func joinError(err error) error {
	var status *websocket.DialError
	if errors.As(err, &status) && errors.Is(status.Err, websocket.ErrBadStatus) {
		return errors.New("no room with this code, or the room is full")
	}
	return err
}

// Publish queues the latest playback for Write to send. It never blocks; a
// newer playback replaces one that was not sent yet. Call it from one goroutine.
func (c *Conn) Publish(p Playback) {
	select {
	case <-c.pending:
	default:
	}
	c.pending <- p
}

// Write sends what Publish queues until the connection closes.
func (c *Conn) Write() error {
	for {
		select {
		case <-c.done:
			return nil
		case p := <-c.pending:
			_ = c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := websocket.JSON.Send(c.ws, p); err != nil {
				return err
			}
		}
	}
}

// Read waits for the room's next message.
func (c *Conn) Read() (Message, error) {
	var message Message
	err := websocket.JSON.Receive(c.ws, &message)
	return message, err
}

// Close leaves the room. When the host closes, the room ends for everyone.
func (c *Conn) Close() {
	select {
	case <-c.done:
	default:
		close(c.done)
		_ = c.ws.Close()
	}
}
