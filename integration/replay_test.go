package integration

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"limbo/internal/fsm"
	"limbo/internal/opstore"
	"limbo/internal/proxy"
	"limbo/internal/sched"
)

func TestKeyReplaySendsTheSameForm(t *testing.T) {
	form := url.Values{"amount": {"2000"}, "metadata[note]": {"a&b=c d+é"}, "payment_method_types[]": {"card", "link"}}.Encode()
	for _, tt := range []struct {
		name    string
		drops   int32 // replies lost before one gets through
		state   fsm.State
		replays int
	}{
		{"succeeds on the last allowed replay", 3, fsm.Confirmed, 3},
		{"stops at max_replays", 9, fsm.Unresolved, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store, _, _ := redisStore(t)
			var sends atomic.Int32
			bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil || r.PostForm.Encode() != form ||
					r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
					t.Errorf("send %d: form %v, headers %v, error %v", sends.Load()+1, r.PostForm, r.Header, err)
				}
				if sends.Add(1) <= tt.drops {
					panic(http.ErrAbortHandler)
				}
			}))
			defer bank.Close()
			routes := decodePolicy(t, replayPolicy(bank.URL, "1m", "3s"))
			aead, err := opstore.NewCipher(make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			startResolver(t, sched.New(store, routes, aead))
			id := postForm(proxy.New(routes, store, "", aead), form)
			if op := waitForState(t, store, id, tt.state); op.Replays != tt.replays || int(sends.Load()) != tt.replays+1 {
				t.Fatalf("%d replays and %d sends", op.Replays, sends.Load())
			}
		})
	}
}

// An upstream that forgets keys would treat a late replay as a new request.
func TestNoReplayAfterStoredBodyExpires(t *testing.T) {
	store, _, _ := redisStore(t)
	var sends atomic.Int32
	bank := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		sends.Add(1)
		panic(http.ErrAbortHandler)
	}))
	defer bank.Close()
	routes := decodePolicy(t, replayPolicy(bank.URL, "300ms", "1s"))
	aead, err := opstore.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	id := postForm(proxy.New(routes, store, "", aead), "amount=1")
	time.Sleep(400 * time.Millisecond) // Limbo is down while the body expires.
	startResolver(t, sched.New(store, routes, aead))
	if op := waitForState(t, store, id, fsm.Unresolved); op.Replays != 0 || sends.Load() != 1 {
		t.Fatalf("%d replays and %d sends", op.Replays, sends.Load())
	}
}

func replayPolicy(origin, ttl, age string) string {
	return `routes:
  - name: charge
    match: {method: POST, path: '^/charge$'}
    upstream: {url: '` + origin + `', connect_timeout: 250ms, timeout: 1s}
    idempotency: {required: true, upstream_honors_key: true}
    classify: {success: [200]}
    body: {store: true, ttl: ` + ttl + `}
    resolve: {strategies: [key_replay, manual], max_replays: 3, max_unknown_age: ` + age + `}
`
}

func postForm(handler http.Handler, form string) string {
	request := httptest.NewRequest(http.MethodPost, "/charge", strings.NewReader(form))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Idempotency-Key", "form")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response.Header().Get("X-Limbo-Operation-Id")
}
