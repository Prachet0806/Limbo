package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"limbo/internal/config"
	"limbo/internal/fsm"
	"limbo/internal/opstore"
	"limbo/internal/proxy"
)

func redisStore(t *testing.T) (*opstore.Store, *redis.Client, string) {
	t.Helper()
	addr := os.Getenv("LIMBO_REDIS_TEST")
	if addr == "" {
		t.Skip("set LIMBO_REDIS_TEST to run against Redis")
	}
	db := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
	prefix := "limbo-test:" + opstore.NewID() + ":"
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cursor := uint64(0)
		for {
			keys, next, err := db.Scan(ctx, cursor, prefix+"*", 500).Result()
			if err != nil {
				break
			}
			if len(keys) != 0 {
				_ = db.Del(ctx, keys...).Err()
			}
			if next == 0 {
				break
			}
			cursor = next
		}
		_ = db.Close()
	})
	if err := db.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	store := opstore.New(db, prefix).WithWriteBatching()
	t.Cleanup(store.Close)
	return store, db, prefix
}

func testProxy(t *testing.T, origin string, store *opstore.Store) *proxy.Handler {
	t.Helper()
	source := fmt.Sprintf(`routes:
  - name: charge
    match: {method: POST, path: '^/charge$'}
    upstream: {url: %s, connect_timeout: 250ms, timeout: 1s}
    idempotency: {required: true, upstream_honors_key: true}
    classify: {success: [201], definitive_failure: [402], ambiguous: [500]}
`, origin)
	policy, err := config.Decode(strings.NewReader(source))
	if err != nil {
		t.Fatal(err)
	}
	return proxy.New(policy.Routes, store, "http://localhost:9090", nil)
}

func call(handler http.Handler, key, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/charge", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", key)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestDurableBeforeSendAndStaleWrite(t *testing.T) {
	store, db, prefix := redisStore(t)
	aof, err := db.ConfigGet(t.Context(), "append*").Result()
	if err != nil {
		t.Fatal(err)
	}
	if aof["appendonly"] != "yes" || aof["appendfsync"] != "always" {
		t.Fatalf("durability gate requires appendonly yes and appendfsync always, got %v", aof)
	}
	observed := make(chan opstore.Operation, 1)
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		keys, _, err := db.Scan(t.Context(), 0, prefix+"op:*", 10000).Result()
		for i, key := range keys {
			if strings.HasSuffix(key, ":history") {
				keys = append(keys[:i], keys[i+1:]...)
				break
			}
		}
		if err != nil || len(keys) != 1 {
			t.Errorf("before upstream response: keys=%v err=%v", keys, err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		id := strings.TrimPrefix(keys[0], prefix+"op:")
		operation, err := store.Get(t.Context(), id)
		if err != nil || operation.State != fsm.Inflight || operation.Attempt != 1 || operation.Version != 1 {
			t.Errorf("before upstream response: operation=%+v err=%v", operation, err)
		}
		observed <- operation
		w.WriteHeader(http.StatusCreated)
	}))
	defer bank.Close()
	proxied := testProxy(t, bank.URL, store)
	recorder := call(proxied, "durable", "{}")
	if recorder.Code != http.StatusCreated {
		t.Fatalf("forward returned %d: %s", recorder.Code, recorder.Body)
	}
	first := <-observed
	if err := store.Apply(t.Context(), first, fsm.Ambiguous, "stale", "", nil); err != opstore.ErrStale {
		t.Fatalf("stale update returned %v", err)
	}
	confirmed, err := store.Get(t.Context(), first.ID)
	if err != nil || confirmed.State != fsm.Confirmed || confirmed.Version != 2 {
		t.Fatalf("after stale update: operation=%+v err=%v", confirmed, err)
	}
}
