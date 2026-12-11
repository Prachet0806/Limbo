# Limbo M0–M5 verification

The local checks used Go 1.25.0 and Redis in Docker Compose with `appendonly yes` and `appendfsync always`. The process-kill tests started fresh proxy processes against the same Redis state.

## M0 — Baseline

The seed-11 Compose mock bank recorded **983 duplicate effects** for **10,000 logical calls** from the direct naive client at concurrency 50. It applied effects for 9,808 distinct references. A separate 500-call Go test recorded 41 duplicate effects with naive retries and zero with stable keys.

## M1 — Durable send and state fence

The bank handler read the operation from AOF-enabled Redis before returning its response and observed `INFLIGHT`, attempt 1, version 1. After confirmation, an update using that first version was rejected and the confirmed operation stayed at version 2.

## M2 — Client outcomes

Sixteen concurrent same-key retries shared one operation ID and made one upstream send in total. The proxy served the saved confirmation, returned 422 when the same key was reused with a different body, and persisted `UNKNOWN` when the bank dropped the response. The bearer-protected status API returned the unknown operation. An unreachable Redis produced 503 and no additional upstream send.

## M3 — Packaged Compose resolution

These are seed-11 runs at 1,000 calls per route and concurrency 50. The 20 unapplied calls on each route were definitive bank rejections. All 1,000 operations on each route were represented in the reconciled ledger.

| Route | Applied references | Duplicate effects | Confirmed live | Confirmed after 202 | Definitive failures | Unresolved | Non-terminal at end |
|---|---:|---:|---:|---:|---:|---:|---:|
| Keyed | 980 | 0 | 885 | 95 by key replay | 20 | 0 | 0 |
| Keyless with lookup | 980 | 0 | 885 | 95 by probe | 20 | 0 | 0 |
| Keyless without lookup | 980 | 0 | 885 | 0 | 20 | 95 | 0 |

The integration test also runs a controlled workload on each route with apply-then-drop faults and zero pre-apply rejections. It checks client operation IDs, effect totals, ledger conservation and dead-letter counts.

## M4 — Recovery and audit

The test killed a compiled proxy after the bank applied the charge. The restarted proxy recovered the operation through `INFLIGHT → UNKNOWN → CONFIRMED` with a single bank effect. Separate tests verified repair of a missing due entry, reclaim of an abandoned stream delivery, and auditable manual resolution with rejection of stale decisions.

## M5 — Crash matrix

The final Linux run passed **429/429 schedules** with **792/792 verified process exits** and **zero violations** on the clean builds. Seeds 11, 22, and 33 each covered 22 single-failpoint schedules and all 121 ordered pairs. Every requested crash produced the expected hook marker and exit status 137.

All four mutants were caught by their expected oracle checks. The untagged proxy also passed the process-kill test with a failpoint configured in its environment, verifying that the hook stayed inactive in the production build. [Full local crash report](../out/crash-report.md).

The source passed Linux vet and integration checks and the native Windows race suite. See the [release results](results.md) for kind qualification and the hosted CI status.

## Reproduce the local checks

- Start Redis with `docker compose -f deploy/compose/compose.yaml up --wait redis`. Set `LIMBO_REDIS_TEST=127.0.0.1:6379` in the test shell. Build an untagged proxy with `go build -o bin/limbo ./cmd/limbo`, set `LIMBO_PROCESS_BIN` to its absolute path, and run `go test -race ./...`. On Windows use the `.exe` suffix and a compatible C compiler for the race build.
- Use `docker compose -f deploy/compose/compose.yaml up --build --wait` for the packaged stack. The routes listen under `/bank`, `/lookup`, and `/blind` on port 8080. The ledger is `GET /v1/ledger` on port 9090 with the configured bearer token. The mock banks expose their effect logs on ports 8070 through 8072. Use fresh mock bank state and a fresh Limbo namespace to reproduce exact counts.
- For the recorded naive run, use `go run ./bench -calls 10000 -concurrency 50 -prefix m0-seed11-`. For the recorded Compose runs, use `go run ./bench -calls 1000 -concurrency 50 -prefix m3-gate11- -keyed -retries 0 -url http://127.0.0.1:8080/bank/v1/charges`. Set `-url` to the corresponding proxy path and `-effects` to the corresponding bank's `/debug/effects` endpoint when testing the lookup and blind routes.
- Run `make explore` on a shell with Go, Make, and Docker. It starts AOF-enabled Redis and runs three seeds with the tagged binary. The complete Markdown report is written to `out/crash-report.md`.
