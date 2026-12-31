package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/redis/go-redis/v9"
	"limbo/demo"
)

// fakeStripe follows Stripe's documented behavior for the endpoints and errors the demo can meet.
// It does not forget keys after 24 hours; TestNoReplayAfterStoredBodyExpires covers that limit.
type fakeStripe struct {
	t          *testing.T
	ignoreKeys bool
	// script lists what happens to the first attempts of an order, before normal handling.
	script map[string][]string

	mu       sync.Mutex
	payments []map[string]any // newest first, as Stripe lists them
	saved    map[string]savedReply
	attempts map[string]int
}

type savedReply struct {
	params string
	status int
	body   any
}

var parameters = []string{"amount", "currency", "confirm", "payment_method", "description", "return_url",
	"metadata[limbo_run]", "metadata[order]"}

func (f *fakeStripe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer sk_test_fake" {
		stripeError(w, 401, "invalid_request_error", "Invalid API Key provided")
		return
	}
	if r.Header.Get("Stripe-Version") != apiVersion {
		f.t.Errorf("%s with Stripe-Version %q", r.Method, r.Header.Get("Stripe-Version"))
	}
	if r.Method == http.MethodGet {
		f.list(w, r)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if err := r.ParseForm(); err != nil || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || key == "" || len(key) > 255 {
		f.t.Errorf("malformed request: key %q, headers %v, error %v", key, r.Header, err)
	}
	for name := range r.PostForm {
		if !slices.Contains(parameters, name) {
			stripeError(w, 400, "invalid_request_error", "Received unknown parameter: "+name)
			return
		}
	}
	order, params := r.PostForm.Get("metadata[order]"), r.PostForm.Encode()
	step := ""
	if n := f.attempts[order]; n < len(f.script[order]) {
		step = f.script[order][n]
	}
	f.attempts[order]++
	switch step { // None of these replies are saved under the key.
	case "rate limited":
		stripeError(w, 429, "invalid_request_error", "Too many requests")
		return
	case "still running":
		stripeError(w, 409, "idempotency_error", "Another request with this key is in progress")
		return
	}
	reply, ok := f.saved[key]
	if ok && reply.params != params {
		f.t.Errorf("key %s was reused with different parameters", key)
		stripeError(w, 400, "idempotency_error", "Keys can only be used with the same parameters")
		return
	}
	if ok && !f.ignoreKeys {
		w.Header().Set("Idempotent-Replayed", "true")
	} else {
		reply = savedReply{params: params}
		if step == "decline" {
			reply.status, reply.body = 402, errorBody("card_error", "Your card was declined")
		} else {
			payment := map[string]any{"id": fmt.Sprintf("pi_%d", len(f.payments)+1), "object": "payment_intent", "status": "succeeded",
				"metadata": map[string]string{"limbo_run": r.PostForm.Get("metadata[limbo_run]"), "order": order}}
			f.payments = slices.Insert(f.payments, 0, payment)
			reply.status, reply.body = 200, payment
			if step == "paid, but 500" {
				reply.status, reply.body = 500, errorBody("api_error", "Something went wrong")
			}
		}
		f.saved[key] = reply
	}
	if step == "paid, reply lost" {
		panic(http.ErrAbortHandler)
	}
	w.WriteHeader(reply.status)
	_ = json.NewEncoder(w).Encode(reply.body)
}

func (f *fakeStripe) list(w http.ResponseWriter, r *http.Request) {
	start := 0
	if after := r.URL.Query().Get("starting_after"); after != "" {
		start = 1 + slices.IndexFunc(f.payments, func(payment map[string]any) bool { return payment["id"] == after })
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	end := min(start+min(limit, 30), len(f.payments)) // Short pages make the demo follow has_more.
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "url": "/v1/payment_intents",
		"data": f.payments[start:end], "has_more": end < len(f.payments)})
}

func errorBody(kind, message string) any {
	return map[string]any{"error": map[string]string{"type": kind, "message": message}}
}

func stripeError(w http.ResponseWriter, status int, kind, message string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorBody(kind, message))
}

func TestDemo(t *testing.T) {
	addr := os.Getenv("LIMBO_REDIS_TEST")
	if addr == "" {
		t.Skip("set LIMBO_REDIS_TEST to run against Redis")
	}
	t.Setenv("STRIPE_SECRET_KEY", "sk_test_fake")
	hurry := func(d *demo.Demo) {
		d.Policy = strings.NewReplacer("max_replays: 10", "max_replays: 2", "max_unknown_age: 5m", "max_unknown_age: 3s").Replace(d.Policy)
	}
	for _, tt := range []struct {
		name        string
		fake        *fakeStripe
		calls, drop int
		change      func(*demo.Demo)
		want        []string
		fails       bool
	}{
		{name: "lost replies and unsaved errors", calls: 100, drop: 30, fake: &fakeStripe{script: map[string][]string{
			"0": {"rate limited"},
			"1": {"paid, reply lost", "still running", "still running"},
			"2": {"paid, reply lost", "rate limited"},
		}}, want: []string{"100 (0 duplicate, 0 missing)", "confirmed key_replay"}},
		// The check must be able to fail: without key support, replays create duplicates.
		{name: "keys ignored", calls: 40, drop: 30, fake: &fakeStripe{ignoreKeys: true}, fails: true},
		// Stripe repeats a saved 500, so only an operator can settle a payment that did go through.
		{name: "saved 500", calls: 1, change: hurry, fake: &fakeStripe{script: map[string][]string{"0": {"paid, but 500"}}},
			want: []string{"Limbo reported unresolved", "1 (0 duplicate, 0 missing)", "500 Internal Server Error"}, fails: true},
		{name: "declined card", calls: 1, fake: &fakeStripe{script: map[string][]string{"0": {"decline"}}},
			want: []string{"Limbo reported failed with status 402", "0 (0 duplicate, 1 missing)", "Your card was declined"}, fails: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
			defer db.Close()
			fake := tt.fake
			fake.t, fake.saved, fake.attempts = t, map[string]savedReply{}, map[string]int{}
			server := httptest.NewServer(fake)
			defer server.Close()
			d := payment(server.URL, "sk_test_fake", tt.calls, tt.drop)
			if tt.change != nil {
				tt.change(&d)
			}
			var out strings.Builder
			if err := d.Run(t.Context(), &out, db); (err != nil) != tt.fails {
				t.Errorf("error: %v", err)
			}
			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("report lacks %q", want)
				}
			}
			if tt.fake.ignoreKeys && strings.Contains(out.String(), "(0 duplicate") {
				t.Error("duplicates went unnoticed")
			}
			t.Logf("report:\n%s", &out)
		})
	}
}
