package youtube

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Loudness struct {
	LoudnessDB float64
}

func parseLoudness(raw json.RawMessage) (Loudness, error) {
	var response struct {
		PlayabilityStatus struct {
			Status string `json:"status"`
		} `json:"playabilityStatus"`
		PlayerConfig struct {
			AudioConfig struct {
				PerceptualLoudnessDb float64 `json:"perceptualLoudnessDb"`
				LoudnessDb           float64 `json:"loudnessDb"`
			} `json:"audioConfig"`
		} `json:"playerConfig"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return Loudness{}, err
	}
	if response.PlayabilityStatus.Status == "UNPLAYABLE" {
		return Loudness{}, errors.New("youtube: player response is unplayable")
	}
	audio := response.PlayerConfig.AudioConfig
	if audio.LoudnessDb != 0 {
		return Loudness{LoudnessDB: audio.LoudnessDb}, nil
	}
	if audio.PerceptualLoudnessDb != 0 {
		return Loudness{LoudnessDB: audio.PerceptualLoudnessDb}, nil
	}
	return Loudness{}, errors.New("youtube: player response has no loudness metadata")
}

func (c *Client) Loudness(ctx context.Context, videoID string) (Loudness, error) {
	if c.cookieAuth == nil {
		return Loudness{}, errors.New("youtube: loudness requires a signed-in session")
	}
	if strings.TrimSpace(videoID) == "" {
		return Loudness{}, errors.New("youtube: loudness requires a video ID")
	}
	raw, err := c.executeAs(ctx, webClient, false, "player", map[string]any{
		"videoId":         videoID,
		"playbackContext": map[string]any{"contentPlaybackContext": map[string]any{}},
	})
	if err != nil {
		return Loudness{}, err
	}
	return parseLoudness(raw)
}

func (c *Client) AudioStream(ctx context.Context, videoID string) (string, time.Duration, error) {
	if c.cookieAuth != nil {
		return "", 0, errors.New("youtube: VisionOS audio streams are resolved anonymously")
	}
	return c.audioStream(ctx, visionOSClient, videoID, map[string]any{}, nil)
}

// Challenges solves the JavaScript challenges of one YouTube player version.
type Challenges interface {
	SignatureTimestamp() int
	Signature(s string) (string, error)
	N(n string) (string, error)
}

// TVAudioStream asks as the TV client, whose URLs carry challenges that js
// solves. A signed-in client asks as its account, which gets Premium formats.
func (c *Client) TVAudioStream(ctx context.Context, videoID string, js Challenges) (string, time.Duration, error) {
	return c.audioStream(ctx, tvClient, videoID, map[string]any{
		"playbackContext": map[string]any{"contentPlaybackContext": map[string]any{
			"html5Preference":    "HTML5_PREF_WANTS",
			"signatureTimestamp": js.SignatureTimestamp(),
		}},
	}, js)
}

func (c *Client) audioStream(ctx context.Context, client innerTubeClient, videoID string, payload map[string]any, js Challenges) (string, time.Duration, error) {
	if strings.TrimSpace(videoID) == "" {
		return "", 0, errors.New("youtube: audio stream requires a video ID")
	}
	if c.cookieAuth == nil && c.currentVisitorData() == "" {
		if _, err := c.executeAs(ctx, musicClient, false, "visitor_id", map[string]any{}); err != nil {
			return "", 0, err
		}
	}
	payload["videoId"], payload["contentCheckOk"], payload["racyCheckOk"] = videoID, true, true
	raw, err := c.executeAs(ctx, client, false, "player", payload)
	if err != nil {
		return "", 0, err
	}
	stream, length, err := parseAudioStream(raw, js)
	if err != nil {
		return "", 0, err
	}
	if err := c.probe(ctx, stream); err != nil {
		return "", 0, err
	}
	return stream, length, nil
}

const firstByteRange = "bytes=0-0"

func (c *Client) probe(ctx context.Context, media string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, media, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Range", firstByteRange)
	req.Header.Set("User-Agent", browserUserAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("youtube: probe audio stream: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("youtube: audio stream answers HTTP %d", resp.StatusCode)
	}
	return nil
}

type audioFormat struct {
	MimeType         string `json:"mimeType"`
	Bitrate          int    `json:"bitrate"`
	URL              string `json:"url"`
	SignatureCipher  string `json:"signatureCipher"`
	ApproxDurationMs string `json:"approxDurationMs"`
	IsDrc            bool   `json:"isDrc"`
	Xtags            string `json:"xtags"`
	AudioTrack       *struct {
		AudioIsDefault bool `json:"audioIsDefault"`
	} `json:"audioTrack"`
}

// parseAudioStream picks the best audio format. Without js it takes only
// formats with a ready URL; with js it also deciphers signed ones.
func parseAudioStream(raw json.RawMessage, js Challenges) (string, time.Duration, error) {
	var response struct {
		PlayabilityStatus struct {
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"playabilityStatus"`
		StreamingData struct {
			AdaptiveFormats []audioFormat `json:"adaptiveFormats"`
		} `json:"streamingData"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return "", 0, err
	}
	if status := response.PlayabilityStatus; status.Status != "OK" {
		return "", 0, fmt.Errorf("youtube: player says %s: %s", status.Status, status.Reason)
	}
	var playable []audioFormat
	for _, format := range response.StreamingData.AdaptiveFormats {
		usable := format.URL != "" || js != nil && format.SignatureCipher != ""
		if strings.HasPrefix(format.MimeType, "audio/") && usable && !format.IsDrc {
			playable = append(playable, format)
		}
	}
	if len(playable) == 0 {
		return "", 0, errors.New("youtube: player lists no audio with a direct URL")
	}
	candidates := originalTrack(playable)
	best := &candidates[0]
	for i := range candidates[1:] {
		if betterAudio(candidates[i+1], *best) {
			best = &candidates[i+1]
		}
	}
	stream, err := streamURL(*best, js)
	if err != nil {
		return "", 0, err
	}
	ms, _ := strconv.ParseInt(best.ApproxDurationMs, 10, 64)
	return stream, time.Duration(ms) * time.Millisecond, nil
}

// originalTrack keeps the formats of the original recording. A dubbed track can
// outrank the original by bitrate, so the language decides before the quality.
func originalTrack(formats []audioFormat) []audioFormat {
	var original, byDefault []audioFormat
	for _, format := range formats {
		if isOriginalAudio(format.Xtags) {
			original = append(original, format)
		}
		if format.AudioTrack != nil && format.AudioTrack.AudioIsDefault {
			byDefault = append(byDefault, format)
		}
	}
	switch {
	case len(original) > 0:
		return original
	case len(byDefault) > 0:
		return byDefault
	}
	return formats
}

// originalAudioTag is the xtags entry {1: "acont", 2: "original"}, encoded as protobuf.
var originalAudioTag = []byte("\n\x05acont\x12\x08original")

func isOriginalAudio(xtags string) bool {
	if xtags == "" {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(xtags, "="))
	return err == nil && bytes.Contains(decoded, originalAudioTag)
}

// betterAudio prefers Opus in WebM over AAC in MP4, then the higher bitrate.
func betterAudio(a, b audioFormat) bool {
	aOpus, bOpus := strings.HasPrefix(a.MimeType, "audio/webm"), strings.HasPrefix(b.MimeType, "audio/webm")
	if aOpus != bOpus {
		return aOpus
	}
	return a.Bitrate > b.Bitrate
}

// streamURL puts the solved signature and n challenge into the format's URL.
func streamURL(format audioFormat, js Challenges) (string, error) {
	if js == nil {
		return format.URL, nil
	}
	raw, query := format.URL, url.Values{}
	if raw == "" {
		cipher, err := url.ParseQuery(format.SignatureCipher)
		if err != nil || cipher.Get("url") == "" || cipher.Get("s") == "" {
			return "", errors.New("youtube: format has an unreadable signatureCipher")
		}
		signature, err := js.Signature(cipher.Get("s"))
		if err != nil {
			return "", fmt.Errorf("youtube: solve the signature: %w", err)
		}
		param := cipher.Get("sp")
		if param == "" {
			param = "signature"
		}
		raw = cipher.Get("url")
		query.Set(param, signature)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("youtube: read the stream URL: %w", err)
	}
	values := parsed.Query()
	if n := values.Get("n"); n != "" {
		solved, err := js.N(n)
		if err != nil {
			return "", fmt.Errorf("youtube: solve the n challenge: %w", err)
		}
		query.Set("n", solved)
	}
	for key := range query {
		values.Set(key, query.Get(key))
	}
	parsed.RawQuery = values.Encode()
	return parsed.String(), nil
}

func (c *Client) ReportPlayback(ctx context.Context, videoID string) error {
	_, err := c.reportPlayback(ctx, videoID, 0, 0, false)
	return err
}

type PlaybackSession struct {
	client       *Client
	watchtimeURL *url.URL
	cpn          string
	startedAt    time.Time
}

func (c *Client) BeginEpisodePlayback(ctx context.Context, videoID string, position, duration time.Duration) (*PlaybackSession, error) {
	return c.reportPlayback(ctx, videoID, position, duration, true)
}

func (c *Client) reportPlayback(ctx context.Context, videoID string, position, duration time.Duration, withWatchtime bool) (*PlaybackSession, error) {
	if c.cookieAuth == nil || strings.TrimSpace(videoID) == "" {
		return nil, nil
	}
	raw, err := c.execute(ctx, "player", map[string]any{
		"videoId":         videoID,
		"playbackContext": map[string]any{"contentPlaybackContext": map[string]any{}},
	})
	if err != nil {
		return nil, err
	}
	root := decodeResponse(raw)
	playbackURL, err := trackingURL(root, "videostatsPlaybackUrl")
	if err != nil {
		return nil, err
	}
	var watchtimeURL *url.URL
	if withWatchtime {
		watchtimeURL, err = trackingURL(root, "videostatsWatchtimeUrl")
		if err != nil {
			return nil, err
		}
	}
	cpn := clientPlaybackNonce()
	params := url.Values{
		"ver": {"2"},
		"c":   {defaultMusicContext},
		"cpn": {cpn},
	}
	if withWatchtime {
		params.Set("state", "playing")
		params.Set("cmt", seconds(position))
		params.Set("len", seconds(duration))
		params.Set("rt", "0")
	}
	if err := c.pingTracking(ctx, playbackURL, params, "playback"); err != nil {
		return nil, err
	}
	if !withWatchtime {
		return nil, nil
	}
	return &PlaybackSession{client: c, watchtimeURL: watchtimeURL, cpn: cpn, startedAt: time.Now()}, nil
}

func (s *PlaybackSession) ReportWatchtime(ctx context.Context, from, to, duration time.Duration, state string, final bool) error {
	if s == nil || s.client == nil || s.watchtimeURL == nil {
		return nil
	}
	params := url.Values{
		"ver":   {"2"},
		"c":     {defaultMusicContext},
		"cpn":   {s.cpn},
		"st":    {seconds(from)},
		"et":    {seconds(to)},
		"cmt":   {seconds(to)},
		"len":   {seconds(duration)},
		"state": {state},
		"rt":    {seconds(time.Since(s.startedAt))},
	}
	if final {
		params.Set("final", "1")
	}
	return s.client.pingTracking(ctx, s.watchtimeURL, params, "watchtime")
}

func trackingURL(root any, key string) (*url.URL, error) {
	tracking := findRenderer(root, key)
	base, _ := tracking.get("baseUrl").(string)
	if base == "" {
		return nil, errors.New("youtube: player response has no " + key)
	}
	target, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	return target, nil
}

func (c *Client) pingTracking(ctx context.Context, target *url.URL, params url.Values, operation string) error {
	if !c.allowInsecureCookieAuth && !isYouTubeURL(target) {
		return errors.New("youtube: refusing to send cookie authentication to a non-YouTube or non-HTTPS URL")
	}
	query := target.Query()
	for key, values := range params {
		query.Del(key)
		for _, value := range values {
			query.Add(key, value)
		}
	}
	requestURL := *target
	requestURL.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", browserUserAgent)
	req.Header.Set("Referer", "https://music.youtube.com/")
	c.setIdentity(req, c.currentVisitorData())
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return responseError(operation, resp)
	}
	c.absorbCookies(resp)
	return nil
}

func seconds(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds(), 'f', 3, 64)
}

const playbackNonceLength = 16

func clientPlaybackNonce() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_"
	b := make([]byte, playbackNonceLength)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[b[i]%byte(len(alphabet))]
	}
	return string(b)
}
