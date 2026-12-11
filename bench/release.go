package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http/httptest"
	"runtime"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"limbo/internal/config"
	"limbo/internal/fsm"
	"limbo/internal/ledgerbank"
	"limbo/internal/observe"
	"limbo/internal/opstore"
	"limbo/internal/proxy"
	"limbo/internal/sched"
	"limbo/internal/workload"
)

type scenario struct {
	route  string
	honors bool
	lookup bool
}

func releaseSuite(ctx context.Context, address string, calls, concurrency, perfCalls int, latencyOnly, writeBatch bool) (qualification, error) {
	report := qualification{
		Host:       fmt.Sprintf("%s %s/%s, %d visible CPUs", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU()),
		Durability: "appendonly yes; appendfsync always; no-appendfsync-on-rewrite no", Concurrency: concurrency, CorrectnessPassed: true,
	}
	db := redis.NewClient(&redis.Options{Addr: address, MaxRetries: -1})
	defer db.Close()
	aof, err := db.ConfigGet(ctx, "*append*").Result()
	if err != nil {
		return report, err
	}
	if aof["appendonly"] != "yes" || aof["appendfsync"] != "always" || aof["no-appendfsync-on-rewrite"] != "no" {
		return report, errors.New("release suite requires Redis AOF with fsync always, including during rewrites")
	}
	scenarios := []scenario{{"R1", true, true}, {"R2", false, true}, {"R3", false, false}}
	seeds := []uint64{11, 22, 33}
	if latencyOnly {
		seeds = nil
	}
	for _, seed := range seeds {
		for _, route := range scenarios {
			for _, client := range []string{"C0", "C1", "C2"} {
				result, err := exercise(ctx, db, route, seed, client, calls, concurrency, 0, writeBatch)
				if err != nil {
					return report, err
				}
				if client == "C2" {
					passed := result.Missing == 0 && result.Duplicates == 0 && result.NonTerminal == 0
					if route.route == "R3" {
						passed = passed && result.Unresolved == result.AppliedUnconfirmed &&
							result.RecordedReplays == 0 && result.AdditionalBankSends == 0
					} else {
						passed = passed && result.AppliedUnconfirmed == 0 && result.Unresolved == 0
					}
					report.CorrectnessPassed = report.CorrectnessPassed && passed
				}
				report.Cases = append(report.Cases, result)
			}
		}
	}
	happy := &report.HappyPath
	timings := &redisTimings{}
	db.AddHook(timings)
	happy.TargetRPS, happy.TargetP95MS = 500, 3
	happy.WriteBatching = writeBatch
	happy.Direct, err = exercise(ctx, db, scenarios[0], 11, "C1", perfCalls, concurrency, happy.TargetRPS, writeBatch)
	if err != nil {
		return report, err
	}
	happy.ViaProxy, err = exercise(ctx, db, scenarios[0], 11, "C2", perfCalls, concurrency, happy.TargetRPS, writeBatch)
	if err != nil {
		return report, err
	}
	happy.AddedP95MS = happy.ViaProxy.Latency.P95MS - happy.Direct.Latency.P95MS
	happy.RedisBegin = percentiles(timings.begin)
	happy.RedisTransition = percentiles(timings.transition)
	report.CorrectnessPassed = report.CorrectnessPassed && happy.Direct.Applied == perfCalls &&
		happy.ViaProxy.Applied == perfCalls && happy.ViaProxy.Missing == 0 && happy.ViaProxy.Duplicates == 0 &&
		happy.ViaProxy.AppliedUnconfirmed == 0 && happy.ViaProxy.NonTerminal == 0
	return report, nil
}

func exercise(ctx context.Context, db *redis.Client, route scenario, seed uint64, client string, calls, concurrency, rate int, writeBatch bool) (result measurement, failure error) {
	log.Printf("benchmark route=%s seed=%d client=%s calls=%d target_rps=%d", route.route, seed, client, calls, rate)
	bankConfig := ledgerbank.Settings{Seed: seed, Lookup: route.lookup, HonorKey: route.honors}
	if rate == 0 {
		bankConfig.DropPercent, bankConfig.RejectPercent, bankConfig.Jitter = 10, 2, 800*time.Microsecond
	}
	bank := ledgerbank.New(bankConfig)
	server := httptest.NewServer(bank.Handler())
	defer server.Close()
	result = measurement{Route: route.route, Seed: seed, Client: client, Calls: calls}
	settings := workload.Settings{URL: server.URL + "/v1/charges", Prefix: "release-", Calls: calls,
		Concurrency: concurrency, Timeout: 3 * time.Second, Keyed: client != "C0", Retries: 1,
		Rate: rate, KeepAlive: rate != 0}
	var store *opstore.Store
	if client == "C2" {
		prefix := "limbo-release:" + opstore.NewID() + ":"
		defer func() { failure = errors.Join(failure, removeBenchmarkKeys(db, prefix)) }()
		policy, err := benchmarkPolicy(route, server.URL)
		if err != nil {
			return result, err
		}
		aead, err := opstore.NewCipher(make([]byte, 32))
		if err != nil {
			return result, err
		}
		metrics := observe.New(slog.New(slog.NewJSONHandler(io.Discard, nil)))
		store = opstore.New(db, prefix).WithObservability(metrics)
		if writeBatch {
			store.WithWriteBatching()
			defer store.Close()
		}
		run, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			sched.New(store, policy.Routes, aead).Run(run)
		}()
		defer func() { cancel(); <-done }()
		front := httptest.NewServer(proxy.New(policy.Routes, store, "", aead))
		defer front.Close()
		settings.URL, settings.Retries = front.URL+"/v1/charges", 0
	}
	started := time.Now()
	responses, err := workload.Run(ctx, settings)
	if err != nil {
		return result, err
	}
	result.AchievedRPS = float64(calls) / time.Since(started).Seconds()
	var operations []opstore.Operation
	if store != nil {
		operations, err = finishedOperations(ctx, store, calls)
		if err != nil {
			return result, err
		}
	}
	measure(&result, bank, responses, operations)
	return result, nil
}

func benchmarkPolicy(route scenario, origin string) (config.Config, error) {
	strategies := "[manual]"
	if route.lookup {
		strategies = "[probe, manual]"
	}
	if route.honors {
		strategies = "[key_replay, probe, manual]"
	}
	source := fmt.Sprintf(`routes:
  - name: %s
    match: {method: POST, path: '^/v1/charges$'}
    upstream: {url: %s, connect_timeout: 500ms, timeout: 2s}
    idempotency: {required: true, upstream_honors_key: %v}
    classify: {success: [201], definitive_failure: [400, 402]}
    body: {store: %v, ttl: 30s}
    probe:
      url: '/v1/charges?client_ref={{.Key}}'
      settle_delay: 100ms
      attempts: 6
      backoff: {initial: 50ms, max: 1s, factor: 2, jitter: 0.1}
      found: {status: 200, jsonpath: '$.data[0].id', exists: true}
      absent: {status: 200, jsonpath: '$.data', length: 0}
      absence: authoritative
      absent_confirmations: 2
    resolve: {strategies: %s, max_replays: 1, max_unknown_age: 15s}
`, route.route, origin, route.honors, route.honors, strategies)
	if !route.lookup {
		source = strings.ReplaceAll(source, "max_unknown_age: 15s", "max_unknown_age: 1s")
	}
	return config.Decode(strings.NewReader(source))
}

func finishedOperations(ctx context.Context, store *opstore.Store, count int) ([]opstore.Operation, error) {
	wait, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	for {
		ledger, err := store.Ledger(wait, time.Hour)
		if err != nil {
			if !errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			break
		}
		var active int64
		for _, counts := range ledger {
			active += counts["non_terminal"]
		}
		if active == 0 {
			break
		}
		select {
		case <-wait.Done():
			return store.List(ctx, "", "", count+1)
		case <-poll.C:
		}
	}
	return store.List(ctx, "", "", count+1)
}

func measure(result *measurement, bank *ledgerbank.Bank, responses []workload.Result, operations []opstore.Operation) {
	effects := make(map[string]int, len(responses))
	for _, effect := range bank.Effects() {
		effects[effect.ClientRef]++
	}
	byKey := make(map[string]opstore.Operation, len(operations))
	for _, op := range operations {
		byKey[op.Key] = op
	}
	requests, probes := bank.Counts()
	latency := make([]time.Duration, 0, len(responses))
	var resolutions []time.Duration
	var completedProbes int
	for _, response := range responses {
		latency = append(latency, response.Elapsed)
		count := effects[response.Ref]
		if count > 0 {
			result.Applied++
			result.Duplicates += count - 1
		} else {
			result.Unapplied++
		}
		result.AdditionalBankSends += max(0, requests[response.Ref]-1)
		if result.Client != "C2" {
			continue
		}
		if response.Outcome == "unknown" {
			result.InitiallyUnknown++
		}
		op, ok := byKey[response.Ref]
		if !ok || op.ID != response.OperationID {
			result.Missing++
		}
		if count > 0 && (!ok || op.State != fsm.Confirmed) {
			result.AppliedUnconfirmed++
		}
		if !ok {
			continue
		}
		result.RecordedReplays += op.Replays
		switch op.State {
		case fsm.Unknown, fsm.Inflight:
			result.NonTerminal++
		case fsm.Unresolved:
			result.Unresolved++
		default:
			if op.UnknownMS > 0 {
				resolutions = append(resolutions, time.Duration(op.UpdatedMS-op.UnknownMS)*time.Millisecond)
				completedProbes += probes[response.Ref]
			}
		}
	}
	result.Latency, result.ResolutionLatency = percentiles(latency), percentiles(resolutions)
	if len(resolutions) != 0 {
		result.ProbesPerResolved = float64(completedProbes) / float64(len(resolutions))
	}
}

func removeBenchmarkKeys(db *redis.Client, prefix string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var keys []string
	iter := db.Scan(ctx, 0, prefix+"*", 2000).Iterator()
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}
	if err := iter.Err(); err != nil {
		return err
	}
	for len(keys) != 0 {
		batch := min(len(keys), 1000)
		if err := db.Unlink(ctx, keys[:batch]...).Err(); err != nil {
			return err
		}
		keys = keys[batch:]
	}
	return nil
}
