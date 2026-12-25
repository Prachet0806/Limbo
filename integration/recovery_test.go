package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"limbo/internal/admin"
	"limbo/internal/config"
	"limbo/internal/fsm"
	"limbo/internal/opstore"
	"limbo/internal/sched"
)

func recoveryPolicy(origin string) string {
	return fmt.Sprintf(`routes:
  - name: charge
    match: {method: POST, path: '^/charge$'}
    upstream: {url: %s, connect_timeout: 100ms, timeout: 800ms}
    idempotency: {required: true}
    classify: {success: [201], definitive_failure: [402]}
    probe:
      url: '/charge?client_ref={{.Key}}'
      settle_delay: 30ms
      attempts: 3
      backoff: {initial: 10ms, max: 100ms, factor: 2}
      found: {status: 200, jsonpath: '$.data[0].id', exists: true}
    resolve: {strategies: [probe, manual], max_unknown_age: 4s}
`, origin)
}

func TestMissingScheduleAndAbandonedJobRecover(t *testing.T) {
	store, _, _ := redisStore(t)
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"effect"}]}`)
	}))
	defer bank.Close()
	policy, err := config.Decode(strings.NewReader(recoveryPolicy(bank.URL)))
	if err != nil {
		t.Fatal(err)
	}
	makeUnknown := func(key string) opstore.Operation {
		t.Helper()
		op, _, err := store.Begin(t.Context(), opstore.NewID(), "charge", key, key, time.Second, opstore.BodyInput{})
		if err != nil {
			t.Fatal(err)
		}
		op, err = store.Change(t.Context(), op, fsm.Ambiguous, "response_lost", "", nil,
			opstore.Options{MaxAgeMS: 4000})
		if err != nil {
			t.Fatal(err)
		}
		return op
	}
	abandoned := makeUnknown("abandoned")
	missing := makeUnknown("missing")
	for _, step := range []func() error{
		func() error { return store.EnsureGroup(t.Context()) },
		func() error { return store.Schedule(t.Context(), abandoned) },
		func() error { return store.MoveDue(t.Context()) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := store.ReadJobs(t.Context(), "gone", 1)
	if err != nil || len(jobs) != 1 || jobs[0].OpID != abandoned.ID {
		t.Fatalf("abandoned claim: %+v %v", jobs, err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		sched.New(store, policy.Routes, nil).Run(ctx)
	}()
	defer func() { stop(); <-done }()
	stats := waitForLedger(t, store, 2)
	if stats["confirmed_probe"] != 2 {
		t.Fatalf("jobs were not both repaired: %s %s %v", missing.ID, abandoned.ID, stats)
	}
}

func TestManualResolutionAuditsAndFences(t *testing.T) {
	store, _, _ := redisStore(t)
	op, _, err := store.Begin(t.Context(), opstore.NewID(), "charge", "manual", "hash", time.Second, opstore.BodyInput{})
	if err != nil {
		t.Fatal(err)
	}
	op, err = store.Change(t.Context(), op, fsm.Ambiguous, "response_lost", "", nil, opstore.Options{MaxAgeMS: 15000})
	if err != nil {
		t.Fatal(err)
	}
	api := admin.New(store, "secret", "")
	route := "/v1/operations/" + op.ID + "/resolve"
	post := func(body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, route, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer secret")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, request)
		return w
	}
	if invalid := post(`{"outcome":"confirmed","reason":" "}`); invalid.Code != 400 {
		t.Fatalf("empty reason returned %d", invalid.Code)
	}
	first := post(`{"outcome":"confirmed","reason":"bank statement verified"}`)
	if first.Code != 200 || !strings.Contains(first.Body.String(), "bank statement verified") ||
		!strings.Contains(first.Body.String(), "admin-token") {
		t.Fatalf("manual decision returned %d %s", first.Code, first.Body)
	}
	if second := post(`{"outcome":"failed","reason":"stale update"}`); second.Code != 409 {
		t.Fatalf("second decision returned %d", second.Code)
	}
	if err := store.Apply(t.Context(), op, fsm.Exhaust, "stale_worker", "", nil); !errors.Is(err, opstore.ErrStale) {
		t.Fatalf("stale worker returned %v", err)
	}
	ledger, err := store.Ledger(t.Context(), time.Hour)
	if err != nil || ledger["charge"]["confirmed_manual"] != 1 || ledger["charge"]["non_terminal"] != 0 {
		t.Fatalf("manual ledger: %v %v", ledger, err)
	}
}

func TestKilledProcessRecoversAsUnknown(t *testing.T) {
	binary := os.Getenv("LIMBO_PROCESS_BIN")
	if binary == "" {
		t.Skip("set LIMBO_PROCESS_BIN to the compiled Limbo binary")
	}
	store, _, prefix := redisStore(t)
	var applied atomic.Int32
	entered := make(chan struct{})
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = io.Copy(io.Discard, r.Body)
			if applied.Add(1) == 1 {
				close(entered)
			}
			select {
			case <-r.Context().Done():
			case <-time.After(4 * time.Second):
			}
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"effect"}]}`)
	}))
	defer bank.Close()
	policyPath := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(policyPath, []byte(recoveryPolicy(bank.URL)), 0600); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 250 * time.Millisecond}
	start := func() (string, func()) {
		t.Helper()
		clientAddr, adminAddr := freeAddress(t), freeAddress(t)
		cmd := exec.Command(binary, "-listen", clientAddr, "-admin-listen", adminAddr,
			"-redis", os.Getenv("LIMBO_REDIS_TEST"), "-namespace", prefix, "-config", policyPath)
		cmd.Env = append(os.Environ(), "LIMBO_ADMIN_TOKEN=process-test", "LIMBO_FAILPOINT=after_inflight_before_send:exit:1")
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		kill := func() {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}
		t.Cleanup(kill)
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			request, _ := http.NewRequest(http.MethodGet, "http://"+adminAddr+"/v1/operations?limit=1", nil)
			request.Header.Set("Authorization", "Bearer process-test")
			response, err := client.Do(request)
			if err == nil {
				response.Body.Close()
				if response.StatusCode == 200 {
					return clientAddr, kill
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("proxy process did not become ready")
		return "", nil
	}
	addr, kill := start()
	callDone := make(chan struct{})
	go func() {
		defer close(callDone)
		request, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/charge", strings.NewReader("{}"))
		request.Header.Set("Idempotency-Key", "applied-before-kill")
		if response, err := (&http.Client{Timeout: time.Second}).Do(request); err == nil {
			response.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("bank never observed the request")
	}
	kill()
	<-callDone
	_, killRestart := start()
	defer killRestart()
	stats := waitForLedger(t, store, 1)
	operations, err := store.List(t.Context(), fsm.Confirmed, "", 10)
	if err != nil || len(operations) != 1 || applied.Load() != 1 || stats["confirmed_probe"] != 1 {
		t.Fatalf("crash recovery: operations=%v applied=%d ledger=%v err=%v", operations, applied.Load(), stats, err)
	}
	history, err := store.History(t.Context(), operations[0].ID)
	if err != nil || len(history) != 3 || history[1]["to"] != string(fsm.Unknown) ||
		history[1]["reason"] != "lease_expired" {
		t.Fatalf("expected INFLIGHT → UNKNOWN → CONFIRMED, got %v %v", history, err)
	}
	t.Logf("killed after bank effect, then recovered through UNKNOWN and probe confirmation")
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}
