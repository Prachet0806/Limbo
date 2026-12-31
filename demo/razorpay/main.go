// Command razorpay sends small test-mode refunds through Limbo while a proxy
// drops some of Razorpay's replies, then counts the refunds that exist.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"limbo/demo"
)

//go:embed policy.yaml
var policy string

const refundPaise = 100 // Razorpay's minimum refund is 1 rupee.

type client struct{ origin, id, secret string }

func main() {
	refunds := flag.Int("refunds", 100, "1-rupee refunds to send")
	drop := flag.Int("drop", 30, "percentage of Razorpay replies to drop")
	redisAddr := flag.String("redis", "127.0.0.1:6379", "Redis address")
	flag.Parse()
	id, secret, ok := strings.Cut(os.Getenv("RAZORPAY_TEST_KEY"), ":")
	if !ok || secret == "" || !strings.HasPrefix(id, "rzp_test_") {
		log.Fatal("set RAZORPAY_TEST_KEY to a test-mode key ID and secret, as rzp_test_...:secret")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	razorpay := client{"https://api.razorpay.com", id, secret}
	payment, err := razorpay.refundablePayment(ctx, *refunds*refundPaise)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("refunding test payment %s", payment)
	db := redis.NewClient(&redis.Options{Addr: *redisAddr, MaxRetries: -1})
	if err := razorpay.refunds(payment, *refunds, *drop).Run(ctx, os.Stdout, db); err != nil {
		log.Fatal(err)
	}
}

func (c client) refunds(payment string, calls, drop int) demo.Demo {
	return demo.Demo{
		Upstream: "Razorpay", Origin: c.origin, Policy: policy, Calls: calls, Drop: drop,
		Clients: 1, // The refunds share one payment, so they go one at a time.
		Request: func(ctx context.Context, limbo, runID string, number int) (*http.Request, error) {
			body, err := json.Marshal(map[string]any{"amount": refundPaise, "speed": "normal",
				"notes": map[string]string{"limbo_run": runID, "number": strconv.Itoa(number)}})
			if err != nil {
				return nil, err
			}
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, limbo+"/v1/payments/"+payment+"/refund", bytes.NewReader(body))
			if err != nil {
				return nil, err
			}
			request.SetBasicAuth(c.id, c.secret)
			request.Header.Set("Content-Type", "application/json")
			return request, nil
		},
		Count: func(ctx context.Context, runID string) (map[string]int, error) { return c.count(ctx, payment, runID) },
	}
}

// refundablePayment finds a recent captured payment with enough left to refund.
func (c client) refundablePayment(ctx context.Context, paise int) (string, error) {
	var payments struct {
		Items []struct {
			ID       string `json:"id"`
			Status   string `json:"status"`
			Currency string `json:"currency"`
			Amount   int    `json:"amount"`
			Refunded int    `json:"amount_refunded"`
		} `json:"items"`
	}
	if err := c.get(ctx, "/v1/payments?count=100", &payments); err != nil {
		return "", err
	}
	for _, payment := range payments.Items {
		if payment.Status == "captured" && payment.Currency == "INR" && payment.Amount-payment.Refunded >= paise {
			return payment.ID, nil
		}
	}
	return "", fmt.Errorf("no captured test payment has %d rupees left to refund: pay a test payment link for at least that much first", paise/100)
}

func (c client) count(ctx context.Context, payment, runID string) (map[string]int, error) {
	const pageSize = 100
	counts := map[string]int{}
	for skip := 0; ; skip += pageSize {
		var page struct {
			Items []struct {
				Status string `json:"status"`
				Notes  any    `json:"notes"` // Empty notes can arrive as [] instead of {}.
			} `json:"items"`
		}
		if err := c.get(ctx, fmt.Sprintf("/v1/payments/%s/refunds?count=%d&skip=%d", payment, pageSize, skip), &page); err != nil {
			return nil, err
		}
		for _, refund := range page.Items {
			notes, _ := refund.Notes.(map[string]any)
			if number, ok := notes["number"].(string); ok && notes["limbo_run"] == runID && refund.Status != "failed" {
				counts[number]++
			}
		}
		if len(page.Items) < pageSize {
			return counts, nil
		}
	}
}

func (c client) get(ctx context.Context, path string, result any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.origin+path, nil)
	if err != nil {
		return err
	}
	request.SetBasicAuth(c.id, c.secret)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("read from Razorpay: %s", response.Status)
	}
	return json.NewDecoder(response.Body).Decode(result)
}
