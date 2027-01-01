package lastfm

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestSignCoversEveryParamExceptIgnoredOnes(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		params := tear.MapOfN(tear.SampledFrom([]string{"api_key", "method", "artist", "sk", "format", "callback", "api_sig", "token"}), tear.SliceOfN(tear.String(), 0, 2), 0, 6).Draw(t, "params")
		values, secret := url.Values(params), tear.String().Draw(t, "secret")
		var b strings.Builder
		for _, name := range slices.Sorted(maps.Keys(values)) {
			if name != "format" && name != "callback" && name != "api_sig" {
				b.WriteString(name + values.Get(name))
			}
		}
		if got, want := Sign(values, secret), fmt.Sprintf("%x", md5.Sum([]byte(b.String()+secret))); got != want {
			t.Fatalf("Sign = %s, want %s", got, want)
		}
	})
}

func fakeServer(t *tear.T, reply string, status int) (*Client, *url.Values) {
	form := new(url.Values)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		*form = r.PostForm
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(s.Close)
	return &Client{Key: "k1", Secret: "s3", Root: s.URL}, form
}

func TestScrobbleSendsSignedBatchWithinLimit(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		plays := make([]Scrobble, tear.OneOf(tear.IntRange(1, 3), tear.Just(MaxBatch), tear.Just(MaxBatch+1)).Draw(t, "n"))
		for i := range plays {
			plays[i] = Scrobble{Track: Track{Artist: tear.String().Draw(t, "artist"), Title: tear.String().Draw(t, "title"), Album: tear.OneOf(tear.Just(""), tear.String()).Draw(t, "album"), Duration: time.Duration(tear.IntRange(0, 500000).Draw(t, "ms")) * time.Millisecond}, Started: time.Unix(tear.Int64Range(0, 2_000_000_000).Draw(t, "at"), 0), Chosen: tear.Bool().Draw(t, "chosen")}
		}
		c, form := fakeServer(t, `{}`, http.StatusOK)
		err := c.Scrobble(context.Background(), "SK", plays)
		if over := len(plays) > MaxBatch; over != (err != nil) || !over && (form.Get("method") != "track.scrobble" || form.Get("api_key") != "k1" || form.Get("sk") != "SK" || form.Get("format") != "json" || form.Get("api_sig") != Sign(*form, "s3")) {
			t.Fatalf("err = %v, form = %v", err, *form)
		} else if over {
			return
		}
		for i, play := range plays {
			suffix := "[" + strconv.Itoa(i) + "]"
			secs := int(play.Duration.Round(time.Second) / time.Second)
			chosen := "0"
			if play.Chosen {
				chosen = "1"
			}
			duration := ""
			if secs > 0 {
				duration = strconv.Itoa(secs)
			}
			if form.Get("artist"+suffix) != play.Artist || form.Get("track"+suffix) != play.Title || form.Get("album"+suffix) != play.Album || form.Has("album"+suffix) != (play.Album != "") || form.Get("duration"+suffix) != duration || form.Has("duration"+suffix) != (secs > 0) || form.Get("timestamp"+suffix) != strconv.FormatInt(play.Started.Unix(), 10) || form.Get("chosenByUser"+suffix) != chosen {
				t.Fatalf("play %d = %v", i, *form)
			}
		}
	})
}

func TestErrorsSayWhetherToRetry(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		code, status, api := tear.SampledFrom([]int{4, 6, 8, 9, 11, 13, 14, 16, 29, 30}).Draw(t, "code"), tear.OneOf(tear.SampledFrom([]int{400, 403, 429, 502, 503}), tear.IntRange(400, 599)).Draw(t, "status"), tear.Bool().Draw(t, "api")
		reply := "not json"
		if api {
			reply = `{"error":` + strconv.Itoa(code) + `,"message":"m"}`
		}
		c, _ := fakeServer(t, reply, status)
		err := c.Scrobble(context.Background(), "SK", []Scrobble{{Track: Track{Artist: "A", Title: "T"}}})
		var e *Error
		asError := errors.As(err, &e)
		if err == nil || InvalidSession(err) != (api && (code == 4 || code == 9)) || Transient(err) != (api && slices.Contains([]int{8, 11, 16, 29}, code) || !api && (status >= 500 || status == http.StatusTooManyRequests)) || api != asError || (api && (e.Code != code || e.Message != "m")) || !Transient(context.DeadlineExceeded) || Transient(context.Canceled) || Transient(nil) || InvalidSession(context.DeadlineExceeded) {
			t.Fatalf("HTTP %d api=%t code=%d: %v, invalid=%t transient=%t", status, api, code, err, InvalidSession(err), Transient(err))
		}
	})
}
