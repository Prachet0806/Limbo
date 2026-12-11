package config

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRoutePathRequiresWholePathMatch(t *testing.T) {
	route := Route{
		Match:    Match{Method: http.MethodPost},
		Upstream: Upstream{URL: "http://localhost", Timeout: time.Second, ConnectTimeout: time.Second},
		Classify: Classify{Success: []int{http.StatusCreated}},
	}
	for _, path := range []string{`/charge$`, `^/charge`, `^/charge\$`} {
		route.Match.Path = path
		if err := route.validate(); err == nil {
			t.Errorf("accepted unanchored pattern %q", path)
		}
	}
	route.Match.Path = `^/charge|/booking$`
	if err := route.validate(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/charge/extra", "/other/booking"} {
		if route.Matches(httptest.NewRequest(http.MethodPost, path, nil)) {
			t.Errorf("partially matched %s", path)
		}
	}
	for _, path := range []string{"/charge", "/booking"} {
		if !route.Matches(httptest.NewRequest(http.MethodPost, path, nil)) {
			t.Errorf("did not match %s", path)
		}
	}
}
