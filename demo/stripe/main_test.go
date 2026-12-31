package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/redis/go-redis/v9"
)

// fakeStripe covers the parts of Stripe the demo relies on: form bodies, saved replies per key, and paged lists.
func fakeStripe(t *testing.T, honorKeys bool) *httptest.Server {
	type payment struct {
		ID       string            `json:"id"`
		Status   string            `json:"status"`
		Metadata map[string]string `json:"metadata"`
	}
	var mu sync.Mutex
	var payments []payment
	saved := map[string]payment{}
	params := map[string]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer sk_test_fake" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodGet {
			start := 0
			if after := r.URL.Query().Get("starting_after"); after != "" {
				start, _ = strconv.Atoi(after)
			}
			end := min(start+30, len(payments))
			_ = json.NewEncoder(w).Encode(map[string]any{"data": payments[start:end], "has_more": end < len(payments)})
			return
		}
		key := r.Header.Get("Idempotency-Key")
		if err := r.ParseForm(); err != nil || r.PostForm.Get("confirm") != "true" || r.PostForm.Get("metadata[order]") == "" || key == "" {
			t.Errorf("payment is not a complete form: %v %v", r.PostForm, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if previous, ok := params[key]; ok && previous != r.PostForm.Encode() {
			t.Errorf("key %s was reused with different parameters", key)
		}
		params[key] = r.PostForm.Encode()
		result, ok := saved[key]
		if !ok || !honorKeys {
			result = payment{ID: strconv.Itoa(len(payments) + 1), Status: "succeeded", Metadata: map[string]string{
				"limbo_run": r.PostForm.Get("metadata[limbo_run]"), "order": r.PostForm.Get("metadata[order]"),
			}}
			payments = append(payments, result)
			saved[key] = result
		}
		_ = json.NewEncoder(w).Encode(result)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestDemo(t *testing.T) {
	addr := os.Getenv("LIMBO_REDIS_TEST")
	if addr == "" {
		t.Skip("set LIMBO_REDIS_TEST to run against Redis")
	}
	t.Setenv("STRIPE_SECRET_KEY", "sk_test_fake")
	db := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
	defer db.Close()

	var out strings.Builder
	if err := payment(fakeStripe(t, true).URL, "sk_test_fake", 100, 30).Run(t.Context(), &out, db); err != nil {
		t.Fatalf("%v\n%s", err, &out)
	}
	if !strings.Contains(out.String(), "100 (0 duplicate, 0 missing)") ||
		!strings.Contains(out.String(), "confirmed key_replay") {
		t.Fatalf("report:\n%s", &out)
	}
	t.Logf("report:\n%s", &out)

	// The check must be able to fail: without key support, replays create duplicates.
	out.Reset()
	err := payment(fakeStripe(t, false).URL, "sk_test_fake", 40, 30).Run(t.Context(), &out, db)
	if err == nil || strings.Contains(out.String(), "(0 duplicate") {
		t.Fatalf("duplicates went unnoticed: %v\n%s", err, &out)
	}
}
