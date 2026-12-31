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

func TestRefunds(t *testing.T) {
	addr := os.Getenv("LIMBO_REDIS_TEST")
	if addr == "" {
		t.Skip("set LIMBO_REDIS_TEST to run against Redis")
	}
	t.Setenv("RAZORPAY_TEST_KEY", "rzp_test_fake:secret")
	type refund struct {
		Status string `json:"status"`
		Amount int    `json:"amount"`
		Notes  any    `json:"notes"`
	}
	var mu sync.Mutex
	// Earlier refunds fill the first page, so the count has to read a second one.
	refunds := make([]refund, 100)
	for i := range refunds {
		refunds[i] = refund{"processed", 100, []string{}}
	}
	saved := map[string]refund{}
	razorpay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if id, secret, _ := r.BasicAuth(); id != "rzp_test_fake" || secret != "secret" {
			t.Errorf("%s %s has no Basic credential", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/payments":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
				{"id": "pay_failed", "status": "failed", "currency": "INR", "amount": 90000},
				{"id": "pay_spent", "status": "captured", "currency": "INR", "amount": 90000, "amount_refunded": 89000},
				{"id": "pay_good", "status": "captured", "currency": "INR", "amount": 50000, "amount_refunded": 10000},
			}})
		case "GET /v1/payments/pay_good/refunds":
			skip, _ := strconv.Atoi(r.URL.Query().Get("skip"))
			count, _ := strconv.Atoi(r.URL.Query().Get("count"))
			start := min(skip, len(refunds))
			_ = json.NewEncoder(w).Encode(map[string]any{"items": refunds[start:min(start+count, len(refunds))]})
		case "POST /v1/payments/pay_good/refund":
			key := r.Header.Get("X-Refund-Idempotency")
			result, ok := saved[key]
			if !ok {
				if err := json.NewDecoder(r.Body).Decode(&result); err != nil || len(key) < 10 || result.Amount != 100 {
					t.Errorf("refund %+v with key %q: %v", result, key, err)
				}
				result.Status = "processed"
				refunds, saved[key] = append(refunds, result), result
			}
			_ = json.NewEncoder(w).Encode(result)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	}))
	defer razorpay.Close()

	c := client{razorpay.URL, "rzp_test_fake", "secret"}
	if _, err := c.refundablePayment(t.Context(), 50000); err == nil {
		t.Error("chose a payment with too little left to refund")
	}
	payment, err := c.refundablePayment(t.Context(), 4000)
	if err != nil || payment != "pay_good" {
		t.Fatalf("chose %q: %v", payment, err)
	}
	db := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1})
	defer db.Close()
	var out strings.Builder
	err = c.refunds(payment, 40, 30).Run(t.Context(), &out, db)
	if err != nil || !strings.Contains(out.String(), "40 (0 duplicate, 0 missing)") || !strings.Contains(out.String(), "confirmed key_replay") {
		t.Fatalf("%v\n%s", err, &out)
	}
	t.Logf("report:\n%s", &out)
}
