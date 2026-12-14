package proxy

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"limbo/internal/config"
	"limbo/internal/fsm"
	"limbo/internal/opstore"
)

// Only a failed connect proves the request never left; "not sent" lets the client retry and resend.
func TestClassify(t *testing.T) {
	route := &config.Route{
		Upstream: config.Upstream{ConnectTimeout: time.Second, Timeout: 2 * time.Second},
		Classify: config.Classify{Success: []int{201}, DefinitiveFailure: []int{402}},
	}
	client := RouteClient(route)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedURL := "http://" + listener.Addr().String()
	_ = listener.Close()
	_, refused := client.Post(closedURL, "application/json", nil)

	dropping := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer dropping.Close()
	_, dropped := client.Post(dropping.URL, "application/json", nil)

	// A reset after the request was read is a *net.OpError too, but not from dial.
	resetting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = conn.(*net.TCPConn).SetLinger(0)
			_ = conn.Close()
		}
	}))
	defer resetting.Close()
	_, reset := client.Post(resetting.URL, "application/json", nil)
	var resetOp *net.OpError
	if !errors.As(reset, &resetOp) || resetOp.Op == "dial" {
		t.Fatalf("expected a non-dial network error, got %v", reset)
	}

	for name, tt := range map[string]struct {
		response *opstore.Response
		err      error
		event    fsm.Event
		outcome  string
	}{
		"connect refused":           {nil, refused, fsm.NotApplied, "not_sent"},
		"dropped after send":        {nil, dropped, fsm.Ambiguous, "unknown"},
		"reset after send":          {nil, reset, fsm.Ambiguous, "unknown"},
		"success status":            {&opstore.Response{Status: 201}, nil, fsm.Success, "confirmed"},
		"definitive failure status": {&opstore.Response{Status: 402}, nil, fsm.Rejection, "failed"},
		"unlisted status":           {&opstore.Response{Status: 500}, nil, fsm.Ambiguous, "unknown"},
	} {
		if tt.response == nil && tt.err == nil {
			t.Fatalf("%s: expected a transport error", name)
		}
		event, _, outcome := Classify(route, tt.response, tt.err)
		if event != tt.event || outcome != tt.outcome {
			t.Errorf("%s: got %s/%s, want %s/%s (err %v)", name, event, outcome, tt.event, tt.outcome, tt.err)
		}
	}
}
