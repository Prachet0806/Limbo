package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/redis/go-redis/v9"
)

// fakeRazorpay follows Razorpay's documented behavior for the endpoints and errors the demo can meet.
// The docs do not say how long keys last or which errors are saved, so it keeps keys and saves no errors.
type fakeRazorpay struct {
	t *testing.T
	// script lists what happens to the first attempts of a refund, before normal handling.
	script map[string][]string

	mu       sync.Mutex
	refunds  []refund
	saved    map[string]refund
	attempts map[string]int
}

type refund struct {
	ID     string `json:"id"`
	Entity string `json:"entity"`
	Status string `json:"status"`
	Amount int    `json:"amount"`
	Speed  string `json:"speed_requested"`
	Notes  any    `json:"notes"`
}

var (
	validKey         = regexp.MustCompile(`^[a-zA-Z0-9_-]{10,}$`)
	documentedErrors = map[string]struct {
		status      int
		description string
	}{
		"busy":           {400, "Request failed because another payment operation is in progress"},
		"still running":  {409, "Another request with the same idempotency key is still in progress."},
		"rate limited":   {429, "Too many requests"},
		"fully refunded": {400, "The payment has been fully refunded already."},
		"no balance":     {400, "Your account does not have enough balance to carry out the refund operation."},
	}
)

func (f *fakeRazorpay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id, secret, _ := r.BasicAuth(); id != "rzp_test_fake" || secret != "secret" {
		f.t.Errorf("%s %s has no Basic credential", r.Method, r.URL.Path)
		razorpayError(w, 401, "The API key/secret provided is invalid.")
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/payments":
		collection(w, []map[string]any{
			{"id": "pay_failed", "status": "failed", "currency": "INR", "amount": 90000},
			{"id": "pay_spent", "status": "captured", "currency": "INR", "amount": 90000, "amount_refunded": 89000},
			{"id": "pay_good", "status": "captured", "currency": "INR", "amount": 50000, "amount_refunded": 10000},
		})
	case "GET /v1/payments/pay_good/refunds":
		skip, _ := strconv.Atoi(r.URL.Query().Get("skip"))
		count, err := strconv.Atoi(r.URL.Query().Get("count"))
		if err != nil || count < 1 || count > 100 {
			razorpayError(w, 400, "count must be an integer between 1 and 100.")
			return
		}
		start := min(skip, len(f.refunds))
		collection(w, f.refunds[start:min(start+count, len(f.refunds))])
	case "POST /v1/payments/pay_good/refund":
		f.refund(w, r)
	default:
		f.t.Errorf("unexpected %s %s", r.Method, r.URL)
		razorpayError(w, 400, "The requested URL was not found on the server.")
	}
}

func (f *fakeRazorpay) refund(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Amount int               `json:"amount"`
		Speed  string            `json:"speed"`
		Notes  map[string]string `json:"notes"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	key := r.Header.Get("X-Refund-Idempotency")
	if err := decoder.Decode(&body); err != nil || !validKey.MatchString(key) || body.Amount < 100 || body.Speed != "normal" ||
		r.Header.Get("Content-Type") != "application/json" {
		f.t.Errorf("malformed refund %+v with key %q: %v", body, key, err)
		razorpayError(w, 400, "malformed refund")
		return
	}
	number, step := body.Notes["number"], ""
	if n := f.attempts[number]; n < len(f.script[number]) {
		step = f.script[number][n]
	}
	f.attempts[number]++
	if failure, ok := documentedErrors[step]; ok {
		razorpayError(w, failure.status, failure.description)
		return
	}
	result, ok := f.saved[key]
	if !ok {
		// Razorpay can answer before the refund is processed.
		result = refund{"rfnd_" + strconv.Itoa(len(f.refunds)), "refund", "pending", body.Amount, body.Speed, body.Notes}
		f.refunds, f.saved[key] = append(f.refunds, result), result
	}
	if step == "refunded, reply lost" {
		panic(http.ErrAbortHandler)
	}
	_ = json.NewEncoder(w).Encode(result)
}

func collection[T any](w http.ResponseWriter, items []T) {
	_ = json.NewEncoder(w).Encode(map[string]any{"entity": "collection", "count": len(items), "items": items})
}

func razorpayError(w http.ResponseWriter, status int, description string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "BAD_REQUEST_ERROR", "description": description}})
}

func TestRefunds(t *testing.T) {
	addr := os.Getenv("LIMBO_REDIS_TEST")
	if addr == "" {
		t.Skip("set LIMBO_REDIS_TEST to run against Redis")
	}
	t.Setenv("RAZORPAY_TEST_KEY", "rzp_test_fake:secret")
	db := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
	defer db.Close()
	for _, tt := range []struct {
		name        string
		script      map[string][]string
		calls, drop int
		want        []string
		fails       bool
	}{
		{name: "lost replies and temporary errors", calls: 40, drop: 30, script: map[string][]string{
			"0": {"busy"},
			"1": {"refunded, reply lost", "still running", "still running"},
			"2": {"refunded, reply lost", "rate limited", "busy"},
		}, want: []string{"40 (0 duplicate, 0 missing)", "confirmed key_replay"}},
		// The first refund went through, so this 400 must not be reported as a failure.
		{name: "replay says already refunded", calls: 1, script: map[string][]string{
			"0": {"refunded, reply lost", "fully refunded", "fully refunded"},
		}, want: []string{"Limbo reported unresolved", "1 (0 duplicate, 0 missing)", "fully refunded already"}, fails: true},
		{name: "refund never accepted", calls: 3, script: map[string][]string{"0": {"no balance", "no balance", "no balance"}},
			want: []string{"Limbo reported unresolved", "(0 duplicate, 1 missing)", "does not have enough balance"}, fails: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeRazorpay{t: t, script: tt.script, saved: map[string]refund{}, attempts: map[string]int{}}
			// Earlier refunds fill the first page, so the count has to read a second one.
			for range 100 {
				fake.refunds = append(fake.refunds, refund{Status: "processed", Amount: 100, Notes: []string{}})
			}
			server := httptest.NewServer(fake)
			defer server.Close()
			c := client{server.URL, "rzp_test_fake", "secret"}
			payment, err := c.refundablePayment(t.Context(), 4000)
			if err != nil || payment != "pay_good" {
				t.Fatalf("chose %q: %v", payment, err)
			}
			if _, err := c.refundablePayment(t.Context(), 50000); err == nil {
				t.Error("chose a payment with too little left to refund")
			}
			d := c.refunds(payment, tt.calls, tt.drop)
			if tt.fails {
				d.Policy = strings.NewReplacer("max_replays: 8", "max_replays: 2", "max_unknown_age: 2m", "max_unknown_age: 3s").Replace(d.Policy)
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
			t.Logf("report:\n%s", &out)
		})
	}
}
