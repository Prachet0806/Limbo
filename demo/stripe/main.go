// Command stripe sends test-mode payments through Limbo while a proxy drops
// some of Stripe's replies, then counts the payments that exist at Stripe.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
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

// apiVersion is pinned because the parameters Stripe accepts depend on it.
const apiVersion = "2026-12-16.endive"

func main() {
	payments := flag.Int("payments", 100, "payments to send")
	drop := flag.Int("drop", 30, "percentage of Stripe replies to drop")
	redisAddr := flag.String("redis", "127.0.0.1:6379", "Redis address")
	flag.Parse()
	key := os.Getenv("STRIPE_SECRET_KEY")
	if !strings.HasPrefix(key, "sk_test_") && !strings.HasPrefix(key, "rk_test_") {
		log.Fatal("set STRIPE_SECRET_KEY to a test-mode key (sk_test_ or rk_test_)")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	db := redis.NewClient(&redis.Options{Addr: *redisAddr, MaxRetries: -1})
	if err := payment("https://api.stripe.com", key, *payments, *drop).Run(ctx, os.Stdout, db); err != nil {
		log.Fatal(err)
	}
}

func payment(origin, key string, calls, drop int) demo.Demo {
	started := time.Now()
	return demo.Demo{
		Upstream: "Stripe", Origin: origin, Policy: policy, Calls: calls, Drop: drop,
		Clients: 5, // A Stripe sandbox allows 25 requests a second.
		Request: func(ctx context.Context, limbo, runID string, number int) (*http.Request, error) {
			form := url.Values{
				"amount": {strconv.Itoa(1000 + number)}, "currency": {"usd"}, "confirm": {"true"},
				"payment_method": {"pm_card_visa"}, "description": {"Limbo demo"},
				"return_url":          {"https://example.com/"}, // For payment methods that redirect; this card does not.
				"metadata[limbo_run]": {runID}, "metadata[order]": {strconv.Itoa(number)},
			}.Encode()
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, limbo+"/v1/payment_intents", strings.NewReader(form))
			if err != nil {
				return nil, err
			}
			request.Header.Set("Authorization", "Bearer "+key)
			request.Header.Set("Stripe-Version", apiVersion)
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			return request, nil
		},
		Count: func(ctx context.Context, runID string) (map[string]int, error) {
			return countPayments(ctx, origin, key, runID, started)
		},
	}
}

func countPayments(ctx context.Context, origin, key, runID string, started time.Time) (map[string]int, error) {
	counts := map[string]int{}
	query := url.Values{"limit": {"100"}, "created[gte]": {strconv.FormatInt(started.Add(-5*time.Minute).Unix(), 10)}}
	for {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/v1/payment_intents?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		request.Header.Set("Authorization", "Bearer "+key)
		request.Header.Set("Stripe-Version", apiVersion)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return nil, err
		}
		var page struct {
			Data []struct {
				ID       string            `json:"id"`
				Status   string            `json:"status"`
				Metadata map[string]string `json:"metadata"`
			} `json:"data"`
			HasMore bool `json:"has_more"`
		}
		err = json.NewDecoder(response.Body).Decode(&page)
		_ = response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("list Stripe payments: %s", response.Status)
		}
		if err != nil {
			return nil, err
		}
		for _, payment := range page.Data {
			if payment.Metadata["limbo_run"] == runID && payment.Status == "succeeded" {
				counts[payment.Metadata["order"]]++
			}
		}
		if !page.HasMore || len(page.Data) == 0 {
			return counts, nil
		}
		query.Set("starting_after", page.Data[len(page.Data)-1].ID)
	}
}
