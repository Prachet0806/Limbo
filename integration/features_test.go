package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"limbo/internal/admin"
	"limbo/internal/config"
	"limbo/internal/fsm"
	"limbo/internal/opstore"
	"limbo/internal/proxy"
	"limbo/internal/sched"
)

func decodePolicy(t *testing.T, source string) []config.Route {
	t.Helper()
	policy, err := config.Decode(strings.NewReader(source))
	if err != nil {
		t.Fatal(err)
	}
	return policy.Routes
}

func startResolver(t *testing.T, resolver *sched.Resolver) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); resolver.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}

func beginUnknown(t *testing.T, store *opstore.Store, key string) opstore.Operation {
	t.Helper()
	op, _, err := store.Begin(t.Context(), opstore.NewID(), "charge", key, key, time.Second, opstore.BodyInput{})
	if err != nil {
		t.Fatal(err)
	}
	op, err = store.Change(t.Context(), op, fsm.Ambiguous, "response_lost", "", nil, opstore.Options{MaxAgeMS: 15000})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Schedule(t.Context(), op); err != nil {
		t.Fatal(err)
	}
	return op
}

func waitForState(t *testing.T, store *opstore.Store, id string, want fsm.State) opstore.Operation {
	t.Helper()
	var op opstore.Operation
	var err error
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if op, err = store.Get(t.Context(), id); err == nil && op.State == want {
			return op
		}
	}
	t.Fatalf("operation never reached %s: %+v %v", want, op, err)
	return op
}

func TestSidecarWithoutRouteLeavesOperationToOthers(t *testing.T) {
	store, _, _ := redisStore(t)
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"effect"}]}`)
	}))
	defer bank.Close()
	op := beginUnknown(t, store, "rollout")
	abandoned, _, err := store.Begin(t.Context(), opstore.NewID(), "charge", "leased", "hash", time.Millisecond, opstore.BodyInput{})
	if err != nil {
		t.Fatal(err)
	}
	startResolver(t, sched.New(store, nil, nil))
	time.Sleep(1200 * time.Millisecond)
	for id, want := range map[string]fsm.State{op.ID: fsm.Unknown, abandoned.ID: fsm.Inflight} {
		if got, err := store.Get(t.Context(), id); err != nil || got.State != want || got.Version > 2 {
			t.Fatalf("sidecar without the route changed the operation: %+v %v", got, err)
		}
	}
	startResolver(t, sched.New(store, decodePolicy(t, recoveryPolicy(bank.URL)), nil))
	waitForState(t, store, op.ID, fsm.Confirmed)
	waitForState(t, store, abandoned.ID, fsm.Confirmed)
}

func TestWebhookDeliversResolvedOutcome(t *testing.T) {
	raw, db, prefix := redisStore(t)
	store := raw.WithOutcomes("charge")
	t.Setenv("LIMBO_TEST_HOOK", "hook-secret")
	received := make(chan opstore.Outcome, 4)
	var status atomic.Int32
	status.Store(http.StatusNoContent)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[{"id":"effect"}]}`)
			return
		}
		var outcome opstore.Outcome
		if err := json.NewDecoder(r.Body).Decode(&outcome); err != nil || r.Header.Get("Authorization") != "Bearer hook-secret" {
			t.Errorf("bad delivery: %v %v", err, r.Header)
		}
		w.WriteHeader(int(status.Load()))
		received <- outcome
	}))
	defer server.Close()
	startResolver(t, sched.New(store, decodePolicy(t, recoveryPolicy(server.URL)+
		"    webhook: {url: '"+server.URL+"/hook', credential_env: LIMBO_TEST_HOOK}\n"), nil))
	next := func(id string) {
		t.Helper()
		select {
		case got := <-received:
			if got.OperationID != id || got.State != string(fsm.Confirmed) || got.ResolvedBy != "probe" || got.Version < 3 || got.TimeMS == 0 {
				t.Fatalf("unexpected outcome %+v", got)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("outcome was not delivered")
		}
	}

	// An operation that never became UNKNOWN has already told its client the outcome.
	live, _, err := store.Begin(t.Context(), opstore.NewID(), "charge", "live", "hash", time.Second, opstore.BodyInput{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Apply(t.Context(), live, fsm.Success, "success", "live", &opstore.Response{Status: 201}); err != nil {
		t.Fatal(err)
	}
	next(beginUnknown(t, store, "delivered").ID)
	for deadline := time.Now().Add(2 * time.Second); db.XLen(t.Context(), prefix+"outcomes").Val() != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("acknowledged outcome is still queued")
		}
	}

	status.Store(http.StatusServiceUnavailable)
	failed := beginUnknown(t, store, "rejected")
	next(failed.ID)
	time.Sleep(50 * time.Millisecond)
	_, pending, err := store.ReclaimOutcomes(t.Context(), "other", "0-0", 0)
	if err != nil || len(pending) != 1 || pending[0].OperationID != failed.ID {
		t.Fatalf("rejected delivery was not kept for retry: %+v %v", pending, err)
	}
}

func TestRecheckConfirmsLateEffect(t *testing.T) {
	store, _, _ := redisStore(t)
	var sends atomic.Int32
	var visible atomic.Bool
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			sends.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		} else if visible.Load() {
			_, _ = io.WriteString(w, `{"data":[{"id":"late"}]}`)
		} else {
			_, _ = io.WriteString(w, `{"data":[]}`)
		}
	}))
	defer bank.Close()
	routes := decodePolicy(t, strings.Replace(recoveryPolicy(bank.URL), "    resolve:",
		"      absent: {status: 200, jsonpath: '$.data', length: 0}\n      absence: authoritative\n      recheck_after: 1s\n    resolve:", 1))
	startResolver(t, sched.New(store, routes, nil))
	handler := proxy.New(routes, store, "", nil)
	id := call(handler, "late", "{}").Header().Get("X-Limbo-Operation-Id")
	waitForState(t, store, id, fsm.Failed)
	visible.Store(true)
	if op := waitForState(t, store, id, fsm.Confirmed); op.ResolvedBy != "recheck" || op.Reason != "late_effect" {
		t.Fatalf("late effect: %+v", op)
	}
	if retry := call(handler, "late", "{}"); retry.Code != http.StatusOK || sends.Load() != 1 {
		t.Fatalf("retry returned %d after %d sends", retry.Code, sends.Load())
	}
	ledger, err := store.Ledger(t.Context(), time.Hour)
	if err != nil || ledger["charge"]["confirmed_recheck"] != 1 || ledger["charge"]["failed_not_applied"] != 0 {
		t.Fatalf("ledger=%v err=%v", ledger, err)
	}
}

func TestReplayRepeatsListedHeaders(t *testing.T) {
	store, _, _ := redisStore(t)
	replayed := make(chan http.Header, 1)
	var sends atomic.Int32
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sends.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		replayed <- r.Header.Clone()
		w.WriteHeader(http.StatusCreated)
	}))
	defer bank.Close()
	routes := decodePolicy(t, `routes:
  - name: charge
    match: {method: POST, path: '^/charge$'}
    upstream: {url: '`+bank.URL+`', connect_timeout: 250ms, timeout: 1s}
    idempotency: {required: true, upstream_honors_key: true}
    classify: {success: [201]}
    body: {store: true, headers: [api-version]}
    resolve: {strategies: [key_replay, manual], max_replays: 1}
`)
	aead, err := opstore.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	startResolver(t, sched.New(store, routes, aead))
	request := httptest.NewRequest(http.MethodPost, "/charge", strings.NewReader("{}"))
	request.Header.Set("Idempotency-Key", "headers")
	request.Header.Set("API-Version", "2026-01-01")
	request.Header.Set("X-Unlisted", "value")
	proxy.New(routes, store, "", aead).ServeHTTP(httptest.NewRecorder(), request)
	select {
	case header := <-replayed:
		if header.Get("API-Version") != "2026-01-01" || header.Get("X-Unlisted") != "" || header.Get("Idempotency-Key") != "headers" {
			t.Fatalf("replay headers: %v", header)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("request was not replayed")
	}
}

func TestStatusTokenAndReconcile(t *testing.T) {
	store, _, _ := redisStore(t)
	paid, declined, live := beginUnknown(t, store, "paid"), beginUnknown(t, store, "declined"), beginUnknown(t, store, "later")
	api := admin.New(store, "secret", "read-only", "charge")
	send := func(token, method, path, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, request)
		return w
	}
	if w := send("read-only", http.MethodGet, "/v1/operations/"+live.ID, ""); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"state":"UNKNOWN"`) || strings.Contains(w.Body.String(), "history") {
		t.Fatalf("status token read returned %d %s", w.Code, w.Body)
	}
	for _, path := range []string{"/v1/operations", "/v1/ledger", "/metrics"} {
		if w := send("read-only", http.MethodGet, path, ""); w.Code != http.StatusNotFound {
			t.Errorf("status token GET %s returned %d", path, w.Code)
		}
	}
	for _, path := range []string{"/v1/operations/" + live.ID + "/resolve", "/v1/reconcile?route=charge"} {
		if w := send("read-only", http.MethodPost, path, "later,confirmed,x\n"); w.Code != http.StatusNotFound {
			t.Errorf("status token POST %s returned %d", path, w.Code)
		}
	}
	if w := httptest.NewRecorder(); true {
		request := httptest.NewRequest(http.MethodGet, "/v1/operations/"+live.ID, nil)
		request.Header.Set("Authorization", "Bearer ")
		admin.New(store, "secret", "").ServeHTTP(w, request)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("empty token returned %d", w.Code)
		}
	}

	// One bad row must leave the good rows untouched.
	if w := send("secret", http.MethodPost, "/v1/reconcile?route=charge", "paid,confirmed,line 1\ndeclined,maybe,line 2\n"); w.Code != 400 {
		t.Fatalf("invalid row returned %d", w.Code)
	}
	if op, err := store.Get(t.Context(), paid.ID); err != nil || op.State != fsm.Unknown {
		t.Fatalf("rejected file changed an operation: %+v %v", op, err)
	}
	w := send("secret", http.MethodPost, "/v1/reconcile?route=charge",
		"paid,confirmed,line 1\ndeclined,failed,line 2\nmissing,failed,line 3\npaid,failed,line 4\n")
	for _, want := range []string{`"row":1,"operation_id":"` + paid.ID + `","outcome":"confirmed"`,
		`"row":2,"operation_id":"` + declined.ID + `","outcome":"failed"`, `"row":3,"error":"operation_not_found"`,
		`"row":4,"operation_id":"` + paid.ID + `","error":"operation_already_decided"`} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("reconcile returned %d %s, want %s", w.Code, w.Body, want)
		}
	}
	waitForState(t, store, paid.ID, fsm.Confirmed)
	waitForState(t, store, declined.ID, fsm.Failed)
}
