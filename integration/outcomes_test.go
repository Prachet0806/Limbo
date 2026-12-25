package integration

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"limbo/internal/admin"
	"limbo/internal/fsm"
	"limbo/internal/opstore"
)

func TestAcceptedOperationContinuesAfterClientCancel(t *testing.T) {
	store, _, _ := redisStore(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
			w.WriteHeader(http.StatusCreated)
		case <-r.Context().Done():
			t.Error("upstream request canceled with the client")
		}
	}))
	defer bank.Close()
	defer unblock()
	handler := testProxy(t, bank.URL, store)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	request := httptest.NewRequest(http.MethodPost, "/charge", strings.NewReader("{}")).WithContext(ctx)
	request.Header.Set("Idempotency-Key", "disconnected")
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.ServeHTTP(recorder, request)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("proxy did not forward the accepted request")
	}
	cancel()
	unblock()
	<-done
	operation, err := store.GetByKey(t.Context(), "charge", "disconnected")
	if err != nil || operation.State != fsm.Confirmed {
		t.Fatalf("client cancellation left operation %+v, error %v", operation, err)
	}
}

func TestBeginIgnoresClientCancel(t *testing.T) {
	store, _, _ := redisStore(t)
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	defer bank.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	request := httptest.NewRequest(http.MethodPost, "/charge", strings.NewReader("{}")).WithContext(ctx)
	request.Header.Set("Idempotency-Key", "gone-before-begin")
	testProxy(t, bank.URL, store).ServeHTTP(httptest.NewRecorder(), request)
	operation, err := store.GetByKey(t.Context(), "charge", "gone-before-begin")
	if err != nil || operation.State != fsm.Confirmed {
		t.Fatalf("canceled client left operation %+v, error %v", operation, err)
	}
}

func TestBodyLimitPreservesDefinitiveOutcome(t *testing.T) {
	for _, tt := range []struct {
		status  int
		outcome string
		state   fsm.State
	}{
		{http.StatusCreated, "confirmed", fsm.Confirmed},
		{http.StatusPaymentRequired, "failed", fsm.Failed},
	} {
		t.Run(tt.outcome, func(t *testing.T) {
			store, _, _ := redisStore(t)
			var sends atomic.Int32
			bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				sends.Add(1)
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(tt.status)
				_, _ = fmt.Fprint(w, strings.Repeat("x", (1<<20)+1))
			}))
			defer bank.Close()
			handler := testProxy(t, bank.URL, store)
			first := call(handler, "large", "{}")
			retry := call(handler, "large", "{}")
			for _, response := range []*httptest.ResponseRecorder{first, retry} {
				if response.Code != tt.status || response.Header().Get("X-Limbo-Outcome") != tt.outcome ||
					response.Header().Get("Content-Type") != "application/json" ||
					!strings.Contains(response.Body.String(), "upstream_response_too_large") || response.Body.Len() > 256 {
					t.Fatalf("status=%d outcome=%s type=%s bytes=%d", response.Code,
						response.Header().Get("X-Limbo-Outcome"), response.Header().Get("Content-Type"), response.Body.Len())
				}
			}
			op, err := store.GetByKey(t.Context(), "charge", "large")
			if err != nil || op.State != tt.state || sends.Load() != 1 ||
				retry.Header().Get("X-Limbo-Replayed") != "true" {
				t.Fatalf("state=%s sends=%d replayed=%s err=%v", op.State, sends.Load(),
					retry.Header().Get("X-Limbo-Replayed"), err)
			}
		})
	}
}

func TestSameKeyDoesNotSendTwice(t *testing.T) {
	store, _, _ := redisStore(t)
	var sends atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if sends.Add(1) == 1 {
			close(started)
			<-release
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprint(w, "charge-result")
	}))
	defer bank.Close()
	defer unblock()
	handler := testProxy(t, bank.URL, store)
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- call(handler, "same", "{}") }()
	select {
	case <-started:
	case response := <-first:
		t.Fatalf("first request concluded before reaching upstream: %d %s", response.Code, response.Body)
	}

	var retries sync.WaitGroup
	ids := make(chan string, 16)
	for range cap(ids) {
		retries.Go(func() {
			response := call(handler, "same", "{}")
			if response.Code != http.StatusAccepted {
				t.Errorf("inflight retry: %d %s", response.Code, response.Body)
			}
			ids <- response.Header().Get("X-Limbo-Operation-Id")
		})
	}
	retries.Wait()
	close(ids)
	unblock()
	live := <-first
	id := live.Header().Get("X-Limbo-Operation-Id")
	for retryID := range ids {
		if retryID != id {
			t.Errorf("retry ID %s differs from %s", retryID, id)
		}
	}
	saved := call(handler, "same", "{}")
	if live.Code != 201 || saved.Code != 201 || saved.Body.String() != "charge-result" ||
		saved.Header().Get("X-Limbo-Replayed") != "true" || sends.Load() != 1 {
		t.Fatalf("live=%d saved=%d:%s sends=%d", live.Code, saved.Code, saved.Body, sends.Load())
	}
	conflict := call(handler, "same", `{"amount":1}`)
	if conflict.Code != 422 || !strings.Contains(conflict.Body.String(), "key_reuse_mismatch") {
		t.Fatalf("same key with new body returned %d %s", conflict.Code, conflict.Body)
	}
}

func TestUnknownStatusAndRedisFailClosed(t *testing.T) {
	store, _, _ := redisStore(t)
	var sends atomic.Int32
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sends.Add(1)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))
	defer bank.Close()
	handler := testProxy(t, bank.URL, store)
	unknown := call(handler, "gone", "{}")
	id := unknown.Header().Get("X-Limbo-Operation-Id")
	if unknown.Code != 202 || unknown.Header().Get("X-Limbo-Outcome") != "unknown" ||
		unknown.Header().Get("Location") != "http://localhost:9090/v1/operations/"+id {
		t.Fatalf("expected 202 status contract, got %d %s", unknown.Code, unknown.Body)
	}
	operation, err := store.Get(t.Context(), id)
	if err != nil || operation.State != fsm.Unknown {
		t.Fatalf("expected durable UNKNOWN, got %+v %v", operation, err)
	}
	api := admin.New(store, "secret", "")
	for _, path := range []string{"/v1/operations/" + id, "/v1/operations?state=unknown&route=charge"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, request)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("unauthorized GET %s returned %d", path, w.Code)
		}
		request.Header.Set("Authorization", "Bearer secret")
		w = httptest.NewRecorder()
		api.ServeHTTP(w, request)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), id) ||
			!strings.Contains(w.Body.String(), string(fsm.Unknown)) {
			t.Fatalf("GET %s returned %d %s", path, w.Code, w.Body)
		}
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	broken := redis.NewClient(&redis.Options{Addr: address, MaxRetries: -1})
	defer broken.Close()
	closed := call(testProxy(t, bank.URL, opstore.New(broken, "unused:")), "different", "{}")
	if closed.Code != 503 || closed.Header().Get("X-Limbo-Outcome") != "not_sent" || sends.Load() != 1 {
		t.Fatalf("store outage returned %d %s with %d total sends", closed.Code, closed.Body, sends.Load())
	}
}
