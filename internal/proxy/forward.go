package proxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"

	"limbo/internal/config"
	"limbo/internal/failpoint"
	"limbo/internal/opstore"
)

const requestLimit = 256 << 10
const responseLimit = 1 << 20

func RouteClient(route *config.Route) *http.Client {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: route.Upstream.ConnectTimeout}).DialContext,
		TLSHandshakeTimeout: route.Upstream.ConnectTimeout,
		Protocols:           protocols,
		DisableCompression:  true,
		MaxIdleConnsPerHost: 16,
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
		return nil, err
	}
	defer response.Body.Close()
	bytes, err := io.ReadAll(io.LimitReader(response.Body, responseLimit+1))
	if err != nil {
		return nil, err
	}
	if len(bytes) > responseLimit {
		return nil, errors.New("upstream response exceeds limit")
	}
	return &opstore.Response{Status: response.StatusCode, Header: endToEnd(response.Header), Body: bytes}, nil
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
