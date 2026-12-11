package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"limbo/internal/workload"
)

func main() {
	var settings workload.Settings
	release := flag.Bool("release", false, "run the three-seed release qualification against Redis")
	latencyOnly := flag.Bool("latency-only", false, "run just the 500 requests/second comparison against Redis")
	writeBatch := flag.Bool("write-batch", false, "group concurrent Redis writes")
	redisAddr := flag.String("redis", "127.0.0.1:6379", "Redis address for release qualification")
	perfCalls := flag.Int("perf-calls", 5000, "calls per 500 requests/second happy-path comparison arm")
	summary := flag.String("summary", "", "print the results of a saved release benchmark JSON report")
	flag.StringVar(&settings.URL, "url", "http://localhost:8070/v1/charges", "workload target")
	effects := flag.String("effects", "http://localhost:8070/debug/effects", "mock bank ground-truth endpoint")
	idle := flag.Bool("idle", false, "stay running as the demo application")
	requestURL := flag.String("request", "", "send one demo diagnostic request")
	method := flag.String("method", http.MethodGet, "diagnostic HTTP method")
	key := flag.String("key", "", "diagnostic idempotency key and client_ref")
	admin := flag.Bool("admin", false, "use the local demo admin token")
	requestTimeout := flag.Duration("request-timeout", 5*time.Second, "diagnostic request timeout")
	flag.StringVar(&settings.Prefix, "prefix", "bench-", "unique reference prefix for this workload")
	flag.IntVar(&settings.Calls, "calls", 10000, "logical calls")
	flag.IntVar(&settings.Concurrency, "concurrency", 50, "parallel clients")
	flag.IntVar(&settings.Retries, "retries", 1, "extra attempts for the direct baseline")
	flag.BoolVar(&settings.Keyed, "keyed", false, "send a stable idempotency key per call")
	flag.DurationVar(&settings.Timeout, "timeout", 3*time.Second, "HTTP timeout per attempt")
	flag.Parse()
	if *summary != "" {
		if err := summarize(*summary, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *idle {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		<-ctx.Done()
		return
	}
	if *requestURL != "" {
		if err := diagnostic(*requestURL, *method, *key, *admin, *requestTimeout); err != nil {
			log.Fatal(err)
		}
		return
	}
	ctx := context.Background()
	if *release || *latencyOnly {
		report, err := releaseSuite(ctx, *redisAddr, settings.Calls, settings.Concurrency, *perfCalls, *latencyOnly, *writeBatch)
		if err != nil {
			log.Fatal(err)
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			log.Fatal(err)
		}
		if !report.CorrectnessPassed {
			os.Exit(1)
		}
		return
	}
	results, err := workload.Run(ctx, settings)
	if err != nil {
		log.Fatal(err)
	}
	counts, err := workload.Count(ctx, &http.Client{Timeout: 10 * time.Second}, *effects, results)
	if err != nil {
		log.Fatal(err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(counts); err != nil {
		log.Fatal(err)
	}
}
