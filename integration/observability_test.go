package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"limbo/internal/admin"
	"limbo/internal/config"
	"limbo/internal/observe"
	"limbo/internal/proxy"
	"limbo/internal/sched"
)

func TestPreferWaitAndMetrics(t *testing.T) {
	raw, _, _ := redisStore(t)
	store := raw.WithObservability(observe.New(nil))
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"known-effect"}]}`))
	}))
	defer bank.Close()
	policy, err := config.Decode(strings.NewReader(recoveryPolicy(bank.URL)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		sched.New(store, policy.Routes, nil).Run(ctx)
	}()
	defer func() { cancel(); <-done }()
	handler := proxy.New(policy.Routes, store, "", nil)
	request := httptest.NewRequest(http.MethodPost, "/charge", strings.NewReader("{}"))
	request.Header.Set("Idempotency-Key", "wait-key")
	request.Header.Set("Prefer", "wait=2")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Preference-Applied") != "wait" ||
		response.Header().Get("X-Limbo-Resolved-By") != "probe" {
		t.Fatalf("prefer wait returned %d %v %s", response.Code, response.Header(), response.Body)
	}
	api := admin.New(store, "secret", "", "charge")
	for path, status := range map[string]int{"/healthz": 204, "/readyz": 204, "/metrics": 401} {
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != status {
			t.Errorf("%s returned %d, want %d", path, w.Code, status)
		}
	}
	metricsRequest := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	metricsRequest.Header.Set("Authorization", "Bearer secret")
	metrics := httptest.NewRecorder()
	api.ServeHTTP(metrics, metricsRequest)
	if metrics.Code != http.StatusOK {
		t.Fatalf("metrics returned %d: %s", metrics.Code, metrics.Body)
	}
	for _, line := range []string{
		`limbo_operations_total{route="charge",final_state="confirmed"} 1`,
		`limbo_probe_total{route="charge",result="found"} 1`,
		`limbo_unknown_current{route="charge"} 0`,
		`limbo_resolution_seconds_count{route="charge",resolved_by="probe"} 1`,
	} {
		if !strings.Contains(metrics.Body.String(), line) {
			t.Errorf("missing metric %s", line)
		}
	}
}
