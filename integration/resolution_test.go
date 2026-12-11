package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"limbo/internal/config"
	"limbo/internal/ledgerbank"
	"limbo/internal/opstore"
	"limbo/internal/proxy"
	"limbo/internal/sched"
	"limbo/internal/workload"
)

func TestResolutionRoutes(t *testing.T) {
	testCases := []struct {
		name     string
		keyed    bool
		lookup   bool
		strategy string
		outcome  string
	}{
		{"keyed", true, true, "[key_replay, probe, manual]", "confirmed_key_replay"},
		{"lookup", false, true, "[probe, manual]", "confirmed_probe"},
		{"blind", false, false, "[manual]", "unresolved"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			store, db, prefix := redisStore(t)
			bank := httptest.NewServer(ledgerbank.New(ledgerbank.Settings{
				Seed: 11, HonorKey: testCase.keyed, Lookup: testCase.lookup, DropPercent: 10,
			}).Handler())
			defer bank.Close()
			source := fmt.Sprintf(`routes:
  - name: charge
    match: {method: POST, path: '^/v1/charges$'}
    upstream: {url: %s, connect_timeout: 250ms, timeout: 1s}
    idempotency: {required: true, upstream_honors_key: %v}
    classify: {success: [201], definitive_failure: [402]}
    body: {store: %v, ttl: 2m}
    probe:
      url: '/v1/charges?client_ref={{.Key}}'
      settle_delay: 25ms
      attempts: 3
      backoff: {initial: 10ms, max: 100ms, factor: 2}
      found: {status: 200, jsonpath: '$.data[0].id', exists: true}
    resolve: {strategies: %s, max_replays: 1, max_unknown_age: 600ms}
`, bank.URL, testCase.keyed, testCase.keyed, testCase.strategy)
			policy, err := config.Decode(strings.NewReader(source))
			if err != nil {
				t.Fatal(err)
			}
			aead, err := opstore.NewCipher(make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithCancel(t.Context())
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				sched.New(store, policy.Routes, aead).Run(ctx)
			}()
			defer func() { stop(); <-stopped }()
			server := httptest.NewServer(proxy.New(policy.Routes, store, "", aead))
			defer server.Close()
			const calls = 120
			results, err := workload.Run(t.Context(), workload.Settings{
				URL: server.URL + "/v1/charges", Prefix: "m3-", Calls: calls, Keyed: true,
				Concurrency: 8, Timeout: 2 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			counts, err := workload.Count(t.Context(), http.DefaultClient, bank.URL+"/debug/effects", results)
			if err != nil || counts.DuplicateEffects != 0 || counts.AppliedOperations != calls || counts.Unknown == 0 {
				t.Fatalf("bank counts=%+v err=%v", counts, err)
			}
			for _, result := range results {
				if result.OperationID == "" {
					t.Fatalf("missing ID for %s", result.Ref)
				}
			}
			stats := waitForLedger(t, store, calls)
			if stats[testCase.outcome] != int64(counts.Unknown) || stats["unsafe_replays"] != 0 {
				t.Fatalf("unexpected resolution with %d unknown: %v", counts.Unknown, stats)
			}
			deadLetters, err := db.XLen(t.Context(), prefix+"dlq").Result()
			if err != nil || deadLetters != stats["unresolved"] {
				t.Fatalf("dead letters=%d unresolved=%d err=%v", deadLetters, stats["unresolved"], err)
			}
			t.Logf("%s bank=%+v ledger=%v", testCase.name, counts, stats)
		})
	}
}

func waitForLedger(t *testing.T, store *opstore.Store, created int64) map[string]int64 {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var stats map[string]int64
	for time.Now().Before(deadline) {
		ledger, err := store.Ledger(t.Context(), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		stats = ledger["charge"]
		if stats["created"] == created && stats["non_terminal"] == 0 {
			total := stats["confirmed_live"] + stats["confirmed_probe"] + stats["confirmed_key_replay"] +
				stats["unresolved"] + stats["failed_definitive"] + stats["failed_not_applied"]
			if total != created {
				t.Fatalf("ledger did not reconcile: %v", stats)
			}
			return stats
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("resolution did not quiesce: %v", stats)
	return nil
}
