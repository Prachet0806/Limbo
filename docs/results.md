# Limbo release results

## Benchmark

`make qualify` runs C0 (naive retries), C1 (keyed direct retries), and C2 (Limbo) against R1 (keyed upstream with lookup), R2 (keyless upstream with lookup), and R3 (keyless upstream without lookup). Each cell uses 10,000 logical calls, concurrency 50, and identical logical references. The bank uses seeds 11, 22 and 33 to choose 10% apply-then-drop, 2% definitive rejection before application, and response jitter. Each cell starts with a fresh bank, and C2 uses a fresh Redis namespace. The matrix totals 270,000 logical calls.

| Seed | Naive duplicate effects per route | Limbo duplicate effects on R1/R2/R3 | Missing Limbo operation records on R1/R2/R3 | R3 unresolved | R3 replays |
|---:|---:|---|---|---:|---:|
| 11 | 962 | 0 / 0 / 0 | 0 / 0 / 0 | 976 | 0 |
| 22 | 991 | 0 / 0 / 0 | 0 / 0 / 0 | 1,019 | 0 |
| 33 | 972 | 0 / 0 / 0 | 0 / 0 / 0 | 990 | 0 |

R1 and R2 confirmed all applied operations. R3 reported exactly the number of applied effects it could not confirm in each seed. The bank definitively rejected 214, 198, and 198 calls per route by seed. The three seeds had no non-terminal Limbo records at the end of the run. Sending a key directly prevented duplicates in C1 on R1. C1 matched the naive duplicate counts on the two routes whose upstream ignored the key.

## Happy-path latency

The comparison ran 5,000 successful calls in each arm with a scheduled rate of 500 requests/s and keep-alive connections. It used the real proxy handler, scheduler, and mock bank with Redis under Docker Desktop. The Windows host had a Ryzen 7 7840HS, 8 physical cores, 16 logical threads, and about 15.2 GiB RAM. The Go 1.26.12 Linux container saw 8 CPUs. Redis used `appendonly yes` and `appendfsync always`. The benchmark formats transition logs and discards the output to decouple terminal I/O.

| Path | Achieved requests/s | p50 | p95 | p99 |
|---|---:|---:|---:|---:|
| Direct | 500.0 | 0.42 ms | 0.62 ms | 0.89 ms |
| Via Limbo | 499.3 | 15.77 ms | 25.66 ms | 33.20 ms |

**Added p95 was 25.05 ms** on December 15, 2026, at commit `39ba041`. Two more latency-only runs the same day measured [23.85 ms](evidence/latency-rerun-1.json) and [29.33 ms](evidence/latency-rerun-2.json). On December 11, runs on Go 1.26.12 and Go 1.25.0 measured 43.63 ms and 24.10 ms. Results vary this much between runs on the same host, so the lower figure does not show that a code change made Limbo faster. Every run missed the 3 ms target in this environment. Added p95 here means the difference between the two independently sampled p95 values.

The [raw report](evidence/release-benchmark.json) contains 27 workload cells, request and resolution latency quantiles, probes per resolved call, bank send counts, and the correctness gate. Review it in a terminal with `go run ./bench -summary docs/evidence/release-benchmark.json`.

### AOF latency profiling

On the original Compose Redis, an unbatched profiling run spent 18.79 ms at p95 waiting for the begin call and 18.03 ms at p95 waiting for the final-state call. These are independent client timings and can include Redis queueing. On a fresh disk-backed Redis volume, the server averaged 0.16 ms per `EVALSHA` and its latency monitor recorded individual AOF fsync stalls up to 48 ms. The synchronous writes and queueing around them dominate the tail. The December 11 sample of 43.63 ms did not capture per-phase timings. The December 15 run did: 12.23 ms at p95 for the begin call and 13.42 ms for the final-state call.

Limbo can pipeline pending writes from concurrent operations through one worker with `limbo -redis-write-batch`. The worker sends available writes immediately and keeps each operation behind its own durable Redis reply before forwarding to the bank or reporting a terminal result. The benchmark requires `appendonly yes`, `appendfsync always`, and `no-appendfsync-on-rewrite no`. [Redis persistence](https://redis.io/docs/latest/management/persistence/)

| Compose Redis run | Unbatched added p95 | Batched added p95 | Batched achieved requests/s |
|---|---:|---:|---:|
| 1 | 57.40 ms | 32.35 ms | 498.9 |
| 2 | 29.91 ms | 32.55 ms | 498.6 |
| 3 | 21.99 ms | 24.50 ms | 499.2 |

Batching reduced added p95 in the slowest Compose run and increased it in the other two. On a dedicated disk-backed Redis instance, two alternating pairs measured 30.32 and 33.18 ms unbatched, versus 25.67 and 27.17 ms batched. Batching remains opt-in because its effect depends on the Redis environment. Neither path reached 3 ms. All six Compose runs applied and confirmed all 5,000 proxied operations with zero missing records or duplicate effects.

A separate durability check sent 128 begin writes and 64 terminal writes, observed seven multi-command pipelines, then killed Redis with SIGKILL. Redis reloaded all 128 records from its persistent AOF. The 64 in-flight records and 64 confirmed records each retained their expected state and version. [Restart log](evidence/latency-aof-restart.log)

With batching enabled, the eight-worker crash matrix passed all 429 schedules, verified all 792 exits, and caught all four mutants. [Crash report](evidence/crash-report.md)

Run the same 500 requests/s comparison with 5,000 calls per arm and 50 clients:

```sh
go run ./bench -latency-only > out/latency-control.json
go run ./bench -latency-only -write-batch > out/latency-optimized.json
```

## Crash and build checks

The Go 1.26.12 Linux crash matrix passed 429 clean schedules and verified all 792 requested exits across seeds 11, 22, and 33. All four deliberate regressions triggered their expected oracle. See the [crash report](evidence/crash-report.md) and [milestone verification](milestone-verification.md). The report lists only the seeded schedules and pass counts, with no timings, so every passing run writes the same file. The release, write-batching and replay reruns each produced this identical report.

Local formatting, module verification, vet, integration, and native Windows race checks passed. Govulncheck v1.10.0 reported zero affected symbols and zero affected imported packages. It recorded one standard-library advisory at module level for an unused path. [GO-2026-7038](https://pkg.go.dev/vuln/GO-2026-7038)

### Replay crash regression

The seed-22 pair `after_absent_before_replay → after_replay_before_persist` could reach recovery after the crash fixture's three-second deadline, which starts at the first `UNKNOWN` transition. A controlled delay reproduced the failure. The replay applied once, the lease expired at +3,140 ms, and the resolver reported `UNRESOLVED` with `resolution_exhausted` at +3,169 ms.

The replay fixture now allows six seconds for recovery, and the oracle observes for up to seven seconds after the final restart. The driver submits one operation per required hit and waits for the first operation to settle before testing a second hit. The delayed-restart regression checks that the replay applied exactly once and reaches `CONFIRMED` after the old deadline.

The full rerun at the original concurrency of eight workers passed 429/429 schedules, verified 792/792 process exits, and caught 4/4 mutants while five integration-suite runs shared the same Redis instance. [Crash report](evidence/crash-report.md)

## kind and chaos

`make demo` ran on kind v0.31.0 with Kubernetes v1.35.0. It ran 1,000 calls per route, produced zero duplicates on all three, and printed a ledger with zero non-terminal operations. Redis reported `appendonly yes` and `appendfsync always` and used a persistent volume.

| Fault | Measured result |
|---|---|
| Force-delete the app and sidecar pod after the bank applies a charge | The expired lease moved through `UNKNOWN`. Recovery confirmed the operation with one bank effect. |
| Stop and restart Redis | The proxy stayed live, readiness returned 503, and a new request was classified `not_sent`. Redis recovered the earlier confirmed operation from AOF. |
| Isolate the bank with a NetworkPolicy | The rule blocked fresh traffic. A new request returned 503 `not_sent`. An already-applied ambiguous operation resolved after the rule was removed and kept one bank effect. |
| Delay a bank response past the route timeout | The client received 202. Limbo later confirmed the operation with one bank effect. |

The local qualification cluster is `limbo-release` with kubeconfig `out/limbo-release.kubeconfig`. The Go 1.26.12 deployment passed the demo and chaos checks again. See the [demo log](evidence/kind-demo-126.log) and [chaos log](evidence/kind-chaos-126.log).

## Acceptance status

| Check | Result |
|---|---|
| AC-1 keyed benchmark | Passed all three seeds. |
| AC-2 blind route | Passed all three seeds with zero replays. |
| AC-3 crash matrix | Passed all 429 schedules and caught four of four mutants. |
| AC-4 kind demo | Passed locally. All four kind chaos scenarios passed. |
| AC-5 happy-path p95 | Measured and reported. The 3 ms performance target was missed. |
| AC-6 CI | Passed on GitHub Actions ([run 6](https://github.com/Prachet0806/Limbo/actions/runs/49481367216), commit `d51152c`): formatting, vet, race and integration tests, the crash smoke run with mutants, and govulncheck. |
