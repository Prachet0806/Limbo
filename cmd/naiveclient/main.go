package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"os"
	"time"

	"limbo/internal/workload"
)

func main() {
	var settings workload.Settings
	flag.StringVar(&settings.URL, "url", "http://localhost:8070/v1/charges", "charge URL")
	flag.StringVar(&settings.Prefix, "prefix", "client-", "unique reference prefix for this workload")
	flag.IntVar(&settings.Calls, "calls", 100, "number of logical requests")
	flag.IntVar(&settings.Concurrency, "concurrency", 10, "parallel clients")
	flag.IntVar(&settings.Retries, "retries", 1, "extra attempts after transport errors or upstream 5xx")
	flag.BoolVar(&settings.Keyed, "keyed", false, "reuse the idempotency key across attempts")
	flag.DurationVar(&settings.Timeout, "timeout", time.Second, "HTTP timeout per attempt")
	flag.Parse()
	results, err := workload.Run(context.Background(), settings)
	if err != nil {
		log.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		log.Fatal(err)
	}
}
