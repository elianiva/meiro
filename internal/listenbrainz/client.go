// Package listenbrainz submits listens to ListenBrainz, or to any server that
// speaks its API (https://listenbrainz.readthedocs.io/en/latest/users/api/core.html).
package listenbrainz

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/elianiva/meiro/internal/lastfm"
)

const (
	// DefaultRoot is the API of listenbrainz.org.
	DefaultRoot = "https://api.listenbrainz.org"
	maxResponse = 1 << 20
)

// Root turns what the user typed into an API root, without the trailing
// "/1": "listen.example.org/apis/listenbrainz/1/" becomes
// "https://listen.example.org/apis/listenbrainz". Empty input is the default.
func Root(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultRoot, nil
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("not a web address")
	}
	path := strings.TrimRight(u.Path, "/")
	path = strings.TrimSuffix(path, "/1")
	return u.Scheme + "://" + u.Host + path, nil
}

// ServerName is how the settings name the server at root.
func ServerName(root string) string {
	if root == "" || root == DefaultRoot {
		return "ListenBrainz"
	}
	if u, err := url.Parse(root); err == nil && u.Host != "" {
		return u.Host
	}
	return root
}

type Client struct {
	// Root is the API root that Root returns; empty means DefaultRoot.
	Root    string
	Version string
	HTTP    *http.Client
}

// Error is an answer other than 200 from the server.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string {
	if e.Message == "" {
		return "listenbrainz answered HTTP " + strconv.Itoa(e.Status)
	}
	return fmt.Sprintf("listenbrainz answered HTTP %d: %s", e.Status, e.Message)
}

// InvalidToken reports whether the server refused the user token.
func InvalidToken(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusUnauthorized
}

// Transient reports whether the same request can succeed later.
func Transient(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Status >= 500 || e.Status == http.StatusTooManyRequests
	}
	return true
}

// ValidateToken returns the name of the user the token belongs to.
func (c *Client) ValidateToken(ctx context.Context, token string) (string, error) {
	var out struct {
		Valid    bool   `json:"valid"`
		UserName string `json:"user_name"`
		Message  string `json:"message"`
	}
	if err := c.call(ctx, http.MethodGet, "validate-token", token, nil, &out); err != nil {
		return "", err
	}
	if !out.Valid {
		return "", &Error{Status: http.StatusUnauthorized, Message: out.Message}
	}
	return out.UserName, nil
}

// PlayingNow tells the server the track has just started.
func (c *Client) PlayingNow(ctx context.Context, token string, t lastfm.Track) error {
	return c.submit(ctx, token, "playing_now", []listen{{TrackMetadata: c.metadata(t)}})
}

// MaxBatch is how many listens Submit takes at a time. The server takes
// 1000; the outbox hands out fewer.
const MaxBatch = 1000

// Submit sends finished plays: one as a single listen, more as an import.
func (c *Client) Submit(ctx context.Context, token string, plays []lastfm.Scrobble) error {
	if len(plays) == 0 {
		return nil
	}
	if len(plays) > MaxBatch {
		return fmt.Errorf("listenbrainz takes %d listens at a time, not %d", MaxBatch, len(plays))
	}
	kind := "import"
	if len(plays) == 1 {
		kind = "single"
	}
	payload := make([]listen, len(plays))
	for i, play := range plays {
		payload[i] = listen{ListenedAt: play.Started.Unix(), TrackMetadata: c.metadata(play.Track)}
	}
	return c.submit(ctx, token, kind, payload)
}

type listen struct {
	ListenedAt    int64         `json:"listened_at,omitempty"`
	TrackMetadata trackMetadata `json:"track_metadata"`
}

type trackMetadata struct {
	ArtistName     string         `json:"artist_name"`
	TrackName      string         `json:"track_name"`
	ReleaseName    string         `json:"release_name,omitempty"`
	AdditionalInfo additionalInfo `json:"additional_info"`
}

type additionalInfo struct {
	DurationMs              int64  `json:"duration_ms,omitempty"`
	MediaPlayer             string `json:"media_player"`
	SubmissionClient        string `json:"submission_client"`
	SubmissionClientVersion string `json:"submission_client_version,omitempty"`
	MusicService            string `json:"music_service"`
}

func (c *Client) metadata(t lastfm.Track) trackMetadata {
	return trackMetadata{
		ArtistName:  t.Artist,
		TrackName:   t.Title,
		ReleaseName: t.Album,
		AdditionalInfo: additionalInfo{
			DurationMs:              t.Duration.Round(time.Second).Milliseconds(),
			MediaPlayer:             "Meiro",
			SubmissionClient:        "Meiro",
			SubmissionClientVersion: c.Version,
			MusicService:            "music.youtube.com",
		},
	}
}

func (c *Client) submit(ctx context.Context, token, kind string, payload []listen) error {
	body, err := json.Marshal(struct {
		ListenType string   `json:"listen_type"`
		Payload    []listen `json:"payload"`
	}{kind, payload})
	if err != nil {
		return err
	}
	return c.call(ctx, http.MethodPost, "submit-listens", token, body, nil)
}

func (c *Client) call(ctx context.Context, method, endpoint, token string, body []byte, out any) error {
	root := c.Root
	if root == "" {
		root = DefaultRoot
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, root+"/1/"+endpoint, reader)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Token "+token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponse))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &failure)
		return &Error{Status: response.StatusCode, Message: failure.Error}
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("reading the listenbrainz answer: %w", err)
		}
	}
	return nil
}
