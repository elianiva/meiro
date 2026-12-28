package youtube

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
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultAPIURL        = "https://music.youtube.com"
	defaultMusicVersion  = "1.20250219.01.00"
	defaultWebVersion    = "2.20260623.01.00"
	defaultMusicContext  = "WEB_REMIX"
	defaultMusicClientID = "67"
)

const maxResponseBytes = 64 << 20

const browserUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

type Options struct {
	HTTPClient *http.Client
	BaseURL    string
	CookieAuth *CookieAuth
}

type Client struct {
	httpClient    *http.Client
	baseURL       string
	visitorDataMu sync.RWMutex
	visitorData   string
	cookieAuth    *CookieAuth
	answered      atomic.Uint64
}

var defaultHTTPClient = func() *http.Client {
	transport := Transport.Clone()
	transport.ResponseHeaderTimeout = patience
	return &http.Client{Transport: transport}
}()

func NewClient(options Options) *Client {
	if options.HTTPClient == nil {
		options.HTTPClient = defaultHTTPClient
	}
	if options.BaseURL == "" {
		options.BaseURL = defaultAPIURL
	}
	return &Client{
		httpClient: options.HTTPClient,
		baseURL:    strings.TrimRight(options.BaseURL, "/"),
		cookieAuth: options.CookieAuth,
	}
}

type clientContext struct {
	Client struct {
		HL            string `json:"hl"`
		GL            string `json:"gl"`
		ClientName    string `json:"clientName"`
		ClientVersion string `json:"clientVersion"`
		VisitorData   string `json:"visitorData,omitempty"`
		DeviceMake    string `json:"deviceMake,omitempty"`
		DeviceModel   string `json:"deviceModel,omitempty"`
		UserAgent     string `json:"userAgent,omitempty"`
		OSName        string `json:"osName,omitempty"`
		OSVersion     string `json:"osVersion,omitempty"`
	} `json:"client"`
	User *clientUserContext `json:"user,omitempty"`
}

type clientUserContext struct {
	OnBehalfOfUser string `json:"onBehalfOfUser,omitempty"`
}

func (c *Client) context() clientContext {
	var ctx clientContext
	ctx.Client.HL = "en"
	ctx.Client.GL = "US"
	if c.cookieAuth == nil {
		ctx.Client.VisitorData = c.currentVisitorData()
	}
	return ctx
}

func (c *Client) currentVisitorData() string {
	c.visitorDataMu.RLock()
	defer c.visitorDataMu.RUnlock()
	return c.visitorData
}

func (c *Client) rememberVisitorData(visitorData string) {
	if visitorData == "" {
		return
	}
	c.visitorDataMu.Lock()
	if c.visitorData == "" {
		c.visitorData = visitorData
	}
	c.visitorDataMu.Unlock()
}

func readBoundedBody(body io.Reader, limit int64, label string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("youtube: read %s: %w", label, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("youtube: %s exceeds %d bytes", label, limit)
	}
	return data, nil
}

type innerTubeClient string

const (
	musicClient        innerTubeClient = "YTMUSIC"
	webClient          innerTubeClient = "WEB"
	androidMusicClient innerTubeClient = "ANDROID_MUSIC"
)

const visionOSClient innerTubeClient = "VISIONOS"

const tvClient innerTubeClient = "TVHTML5"

const (
	visionOSVersion   = "1.02"
	visionOSUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 15_7_3) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15"
)

const (
	tvVersion   = "5.20260707"
	tvUserAgent = "Mozilla/5.0 (SMART-TV; Linux; Tizen 2.4.0) AppleWebKit/538.1 (KHTML, like Gecko) Version/2.4.0 TV Safari/538.1"
)

const (
	androidMusicVersion   = "7.21.50"
	androidMusicUserAgent = "com.google.android.apps.youtube.music/" + androidMusicVersion + " (Linux; U; Android 14) gzip"
)

func (c *Client) execute(ctx context.Context, endpoint string, payload map[string]any) (json.RawMessage, error) {
	return c.executeAs(ctx, musicClient, true, endpoint, payload)
}

func (c *Client) executeAs(ctx context.Context, client innerTubeClient, audioOnly bool, endpoint string, payload map[string]any) (json.RawMessage, error) {
	private, _ := ctx.Value(privateRequestKey{}).(bool)
	if private && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	requestContext := c.context()
	device := &requestContext.Client
	clientID, userAgent := "", browserUserAgent
	switch client {
	case musicClient:
		device.ClientName, clientID, device.ClientVersion = defaultMusicContext, defaultMusicClientID, defaultMusicVersion
	case webClient:
		device.ClientName, clientID, device.ClientVersion = "WEB", "1", defaultWebVersion
	case androidMusicClient:
		device.ClientName, clientID, device.ClientVersion = "ANDROID_MUSIC", "21", androidMusicVersion
		userAgent = androidMusicUserAgent
	case visionOSClient:
		device.ClientName, clientID, device.ClientVersion = "VISIONOS", "101", visionOSVersion
		device.DeviceMake, device.DeviceModel, device.OSName, device.OSVersion = "Apple", "RealityDevice17,1", "visionOS", "26.5.23O471"
		userAgent, device.UserAgent = visionOSUserAgent, visionOSUserAgent
	case tvClient:
		device.ClientName, clientID, device.ClientVersion = "TVHTML5", "7", tvVersion
		device.DeviceMake, device.DeviceModel, device.OSName, device.OSVersion = "Samsung", "UKS9800", "Tizen", "2.4.0"
		userAgent, device.UserAgent = tvUserAgent, tvUserAgent
	}
	if c.cookieAuth != nil {
		requestContext.User = &clientUserContext{OnBehalfOfUser: c.cookieAuth.onBehalfOfUser}
	}
	payload["context"] = requestContext
	if audioOnly {
		payload["isAudioOnly"] = true
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("youtube: encode request: %w", err)
	}
	endpointURL := c.baseURL + "/youtubei/v1/" + strings.TrimLeft(endpoint, "/")
	parsedURL, err := url.Parse(endpointURL)
	if err != nil {
		return nil, fmt.Errorf("youtube: invalid API URL: %w", err)
	}
	if c.cookieAuth != nil && !isYouTubeURL(parsedURL) {
		return nil, errors.New("youtube: refusing to send cookie authentication to a non-YouTube or non-HTTPS URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, parsedURL.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	origin := parsedURL.Scheme + "://" + parsedURL.Host
	req.Header.Set("Origin", origin)
	req.Header.Set("Referer", origin+"/")
	if c.cookieAuth != nil {
		req.Header.Set("X-Origin", origin)
	}
	req.Header.Set("X-YouTube-Client-Name", clientID)
	req.Header.Set("X-YouTube-Client-Version", device.ClientVersion)
	c.setIdentity(req, requestContext.Client.VisitorData)
	if private && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var resp *http.Response
	if readEndpoint(endpoint) {
		resp, err = DoRead(c.httpClient, req, maxResponseBytes+1)
	} else {
		resp, err = c.httpClient.Do(req)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("youtube: %s request: %w", endpoint, err)
		}
		return nil, fmt.Errorf("youtube: %s request failed: %w", endpoint, ErrUnreachable)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if private {
			return nil, &HTTPStatusError{Code: resp.StatusCode, RetryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now())}
		}
		return nil, responseError(endpoint, resp)
	}
	c.absorbCookies(resp)
	responseBody, err := readBoundedBody(resp.Body, maxResponseBytes, endpoint+" response")
	if err != nil {
		return nil, err
	}
	c.answered.Add(1)
	var responseMetadata struct {
		ResponseContext struct {
			VisitorData string `json:"visitorData"`
		} `json:"responseContext"`
	}
	if err := json.Unmarshal(responseBody, &responseMetadata); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			return nil, fmt.Errorf("youtube: decode %s response: invalid JSON", endpoint)
		}
	} else {
		c.rememberVisitorData(responseMetadata.ResponseContext.VisitorData)
	}
	// Only a write reply can carry a refusal. Reads return the page as is.
	if private && !readEndpoint(endpoint) && collectionWriteRefused(responseBody) {
		return nil, ErrCollectionWriteRefused
	}
	return json.RawMessage(responseBody), nil
}

// readEndpoint reports whether a request to endpoint changes nothing, so
// that it can go out twice. An endpoint not listed here counts as a write.
func readEndpoint(endpoint string) bool {
	switch endpoint {
	case "account/account_menu", "browse", "music/get_search_suggestions", "next", "player", "search", "visitor_id":
		return true
	}
	return false
}

func (c *Client) CookieAuth() *CookieAuth { return c.cookieAuth }

// Answered counts the requests YouTube Music answered with a success, so a
// caller can tell that the network is back without a request of its own.
func (c *Client) Answered() uint64 { return c.answered.Load() }

func (c *Client) absorbCookies(resp *http.Response) {
	if c.cookieAuth != nil {
		c.cookieAuth.absorb(resp, time.Now())
	}
}

func (c *Client) setIdentity(req *http.Request, visitorData string) {
	if visitorData != "" && c.cookieAuth == nil {
		req.Header.Set("X-Goog-Visitor-Id", visitorData)
	}
	if c.cookieAuth != nil {
		req.Header.Set("Cookie", c.cookieAuth.Cookie())
		origin := req.URL.Scheme + "://" + req.URL.Host
		req.Header.Set("Authorization", c.cookieAuth.authorization(time.Now(), origin))
		req.Header.Set("X-Goog-Authuser", strconv.Itoa(c.cookieAuth.accountIndex))
		if c.cookieAuth.onBehalfOfUser != "" {
			req.Header.Set("X-Goog-PageId", c.cookieAuth.onBehalfOfUser)
		}
	}
}

func isYouTubeURL(endpoint *url.URL) bool {
	if endpoint.Scheme != "https" || endpoint.User != nil {
		return false
	}
	host := strings.ToLower(endpoint.Hostname())
	return host == "youtube.com" || strings.HasSuffix(host, ".youtube.com")
}

var ErrUnreachable = errors.New("could not reach YouTube Music")

var ErrUnauthorized = errors.New("youtube: the session was rejected")

type privateRequestKey struct{}

// PrivateRequest suppresses HTTP error body diagnostics for account data.
func PrivateRequest(ctx context.Context) context.Context {
	return context.WithValue(ctx, privateRequestKey{}, true)
}

type HTTPStatusError struct {
	Code       int
	RetryAfter time.Duration
}

func (err *HTTPStatusError) Error() string {
	return fmt.Sprintf("YouTube Music returned HTTP %d", err.Code)
}

func (err *HTTPStatusError) Is(target error) bool {
	return target == ErrUnauthorized && (err.Code == http.StatusUnauthorized || err.Code == http.StatusForbidden)
}

func retryAfter(value string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseUint(value, 10, 64); err == nil && seconds > 0 {
		const maxSeconds = uint64((1<<63 - 1) / int64(time.Second))
		return time.Duration(min(seconds, maxSeconds)) * time.Second
	}
	if until, err := http.ParseTime(value); err == nil && until.After(now) {
		return until.Sub(now)
	}
	return time.Minute
}

const maxErrorDiagnosticBytes = 256

func responseError(operation string, resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorDiagnosticBytes+1))
	diagnostic := strings.TrimSpace(string(data))
	if int64(len(data)) > maxErrorDiagnosticBytes || strings.ContainsAny(diagnostic, "<>\r\n") || strings.Contains(diagnostic, "://") || strings.Contains(strings.ToLower(diagnostic), "cookie") || strings.Contains(strings.ToLower(diagnostic), "signature=") {
		diagnostic = "server returned an unreadable error response"
	} else {
		diagnostic = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, diagnostic)
	}
	if diagnostic == "" {
		diagnostic = http.StatusText(resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("youtube: %s returned HTTP %d: %s: %w", operation, resp.StatusCode, diagnostic, ErrUnauthorized)
	}
	return fmt.Errorf("youtube: %s returned HTTP %d: %s", operation, resp.StatusCode, diagnostic)
}
