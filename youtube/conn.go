package youtube

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"
)

// A connection that brought nothing for sendPing gets a ping, and is dropped
// when no answer comes within pingTimeout. On a slow link the answer can queue
// behind a download for seconds, so a shorter pingTimeout drops connections
// that work.
const (
	sendPing    = 5 * time.Second
	pingTimeout = 10 * time.Second
)

// patience is how long a request may wait for its answer.
const patience = 30 * time.Second

// Transport is for every client that talks to YouTube's hosts. It notices an
// HTTP/2 connection that died without a word, as after a change of network.
// Without the ping every request waits on it until the system gives up, which
// takes 15 minutes on Linux.
var Transport = func() *http.Transport {
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	}
	transport.HTTP2 = &http.HTTP2Config{SendPingTimeout: sendPing, PingTimeout: pingTimeout}
	return transport
}()

// DoRead sends req and reads up to limit bytes of the answer into memory. When
// the connection breaks first, it asks once more on another one, within the
// patience of the first try. Never pass a request that changes something: the
// server may have acted on it before the connection broke.
func DoRead(client *http.Client, req *http.Request, limit int64) (*http.Response, error) {
	started := time.Now()
	resp, connected, err := readOnce(client, req, limit)
	left := patience - time.Since(started)
	if err == nil || !connected || left <= 0 || req.Context().Err() != nil {
		return resp, err
	}
	ctx, cancel := context.WithTimeout(req.Context(), left)
	defer cancel()
	again := req.Clone(ctx)
	if req.GetBody != nil {
		body, bodyErr := req.GetBody()
		if bodyErr != nil {
			return nil, err
		}
		again.Body = body
	}
	resp, _, againErr := readOnce(client, again, limit)
	if againErr != nil && req.Context().Err() == nil {
		return nil, err // not the deadline set here, which the caller does not know
	}
	return resp, againErr
}

// readOnce reports connected when req got a connection, so a failure to reach the
// server at all is told apart from a connection that broke.
func readOnce(client *http.Client, req *http.Request, limit int64) (resp *http.Response, connected bool, err error) {
	var got atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { got.Store(true) }}
	resp, err = client.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	if err != nil {
		return nil, got.Load(), err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	_ = resp.Body.Close()
	if err != nil {
		return nil, got.Load(), err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, true, nil
}
