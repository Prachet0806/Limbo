package proxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"

	"limbo/internal/config"
	"limbo/internal/failpoint"
	"limbo/internal/fsm"
	"limbo/internal/opstore"
)

const requestLimit = 256 << 10
const responseLimit = 1 << 20

// errNotConnected marks a request that never had a connection to be written to.
var errNotConnected = errors.New("upstream connection not established")

func RouteClient(route *config.Route) *http.Client {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: route.Upstream.ConnectTimeout}).DialContext,
		TLSHandshakeTimeout: route.Upstream.ConnectTimeout,
		Protocols:           protocols,
		DisableCompression:  true,
		MaxIdleConnsPerHost: 100,
		// Close idle connections before the upstream does: a request that loses that race is UNKNOWN.
		IdleConnTimeout: route.Upstream.IdleTimeout,
	}
	return &http.Client{
		Timeout: route.Upstream.Timeout, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func Forward(ctx context.Context, route *config.Route, client *http.Client, original *http.Request, body []byte) (*opstore.Response, error) {
	target, err := url.Parse(route.Upstream.URL)
	if err != nil {
		return nil, err
	}
	target.Path, target.RawPath = original.URL.Path, original.URL.RawPath
	if route.Upstream.Path != "" {
		target.Path, target.RawPath = route.Upstream.Path, ""
	}
	target.RawQuery = original.URL.RawQuery
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	if failpoint.Enabled {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			WroteRequest: func(info httptrace.WroteRequestInfo) {
				if info.Err == nil {
					failpoint.Hit("after_request_written")
				}
			},
		})
	}
	request, err := http.NewRequestWithContext(ctx, original.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.GetBody = nil
	if len(body) == 0 {
		request.Body = io.NopCloser(bytes.NewReader(nil))
		request.ContentLength = 0
	}
	request.Header = endToEnd(original.Header)
	response, err := client.Do(request)
	if err != nil {
		if !connected.Load() {
			return nil, fmt.Errorf("%w: %w", errNotConnected, err)
		}
		return nil, err
	}
	defer response.Body.Close()
	result := &opstore.Response{Status: response.StatusCode, Header: endToEnd(response.Header)}
	event, _, _ := Classify(route, result, nil)
	if event == fsm.Ambiguous {
		// Drain a small body so the keep-alive connection can be reused during 5xx bursts.
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))
		return result, nil
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, responseLimit+1))
	switch {
	case len(data) > responseLimit:
		result.Header = http.Header{"Content-Type": {"application/json"}}
		result.Body = []byte(`{"error":{"code":"upstream_response_too_large","retryable":false}}`)
	case err != nil:
		result.Header = http.Header{"Content-Type": {"application/json"}}
		result.Body = []byte(`{"error":{"code":"upstream_response_incomplete","retryable":false}}`)
	default:
		result.Body = data
	}
	return result, nil
}

func endToEnd(headers http.Header) http.Header {
	copy := headers.Clone()
	for _, line := range headers.Values("Connection") {
		for _, name := range strings.Split(line, ",") {
			copy.Del(strings.TrimSpace(name))
		}
	}
	for _, name := range []string{
		"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
		"Proxy-Authorization", "TE", "Trailer", "Transfer-Encoding", "Upgrade",
		"Content-Length",
	} {
		copy.Del(name)
	}
	return copy
}
