# Limbo implementation plan

Source: *Limbo: PRD, architecture and technical specification*, December 11, 2026.

## Estimate

Plan for **57–84 engineering hours** from the empty workspace to a release candidate that has run all six acceptance checks. Reserve about **70 hours** for one developer using coding assistance. That is roughly **8–11 eight-hour workdays**, rounded up, or **2–3 workweeks** at about 30 focused hours per week. The estimate includes implementation, tests, debugging, evidence runs, and documentation. It assumes Docker, a Go toolchain, and kind can run on the developer machine. Long benchmark and crash runs can overlap with documentation and review. Time the crash runner in M5 to confirm that the full matrix fits the schedule.

The PRD’s **39 hours** is the original timebox. Use its cut lines to prioritize a demonstration if that timebox is fixed. The planning range accounts for Redis crash windows, positive evidence that each crash hook fired, deterministic mutant detection, and the kind and CI qualification run. The file estimate is a proposed layout. Files can be split or merged during implementation.

## Delivery order

| Phase | Deliverable and exit gate | PRD hours | Estimated hours | Cumulative hours |
|---|---|---:|---:|---:|
| M0 | Bootstrap Go, CI, Compose Redis, ledgerbank, and baseline clients. Record a seed for which direct naive retries produce duplicate effects. | 3 | 4–6 | 4–6 |
| M1 | Implement strict route loading, Redis-backed begin and transition, the Go state machine, and HTTP forwarding. Verify with real Redis that the send follows a successful durable begin and a stale write fails. | 6 | 8–12 | 12–18 |
| M2 | Handle transport and HTTP outcomes, the 202 contract, stored responses, and status lookup and listing. Race concurrent same-key requests and verify one upstream send. Verify that Redis failure before begin produces 503 with zero sends. | 4 | 5–7 | 17–25 |
| M3 | Run the sorted-set scheduler, stream worker, HTTP probes, guarded replay, encrypted replay storage, deadline handling, and ledger. Run the three routes on Compose and check the R1 and R2 no-duplicate hypothesis and the R3 no-replay rule. | 6 | 9–13 | 26–38 |
| M4 | Recover expired leases and pending stream entries, repair missing schedules, and add audited manual resolution. Kill the proxy during forwarding and confirm that the abandoned attempt becomes UNKNOWN. Verify stale worker and operator transitions compete through one CAS. | 3 | 5–8 | 31–46 |
| M5 | Add tagged failpoints, process restarts, the oracle, ordered pairs, and four mutants. Require evidence of every requested crash, no clean-run violations, and rejection of all four mutants. | 9 | 13–19 | 44–65 |
| M6 | Ship the kind sidecar, Redis with AOF and a persistent volume, and chaos scripts. Verify sidecar loss, Redis restart, bank network isolation, and bank delay on the installed cluster. | 4 | 6–9 | 50–74 |
| M7 | Finish metrics, structured transition logs, readiness and liveness, and bounded `Prefer: wait`. Run and record the full benchmark, final crash matrix, kind demo, and hosted CI. Publish measured values and check AC-1 through AC-6. | 4 | 7–10 | 57–84 |

| Scope cut | Estimated cumulative time | Evidence available |
|---|---:|---|
| Compose demo, M3 | 26–38 h | Resolution and benchmark results |
| Recovery paths, M4 | 31–46 h | Targeted Redis and process-restart checks |
| Compose plus full harness, M5 | 44–65 h | Verified crash schedules and four detected mutants, subject to the gate below |
| Full release candidate, M7 | 57–84 h | Benchmarks, kind chaos, release docs, and hosted CI evidence |

For a fixed 39-hour build, finish the Compose result first and spend the remaining hours on recovery. Defer kind before dropping ordered crash pairs. If pairs are deferred, report the completed singles and mutants and leave AC-3 open. Keep FR-21 (OpenTelemetry) and FR-22 (a second probe backend) outside these estimates because the PRD lists both as stretch. The plan includes FR-1 through FR-20.

## Implementation decisions that affect the estimate

1. **Durable begin and send classification (M1–M2).** Use Redis AOF `always` in the evidence environments. Persist INFLIGHT, its key binding, and its lease before sending. Classify `not_sent` only for a provable pre-send error. Treat an uncertain write, reset, or unlisted upstream status as UNKNOWN. If Redis fails after a send, return UNKNOWN with the durable operation ID and allow recovery to resolve it. Disable implicit HTTP transport retries and redirects on effecting calls. Make FP1 fire after the atomic create transaction. This preserves the PRD’s atomic begin and requires updating FP1’s draft description of a separately persisted NEW state.
2. **Replay ownership and expiry (M1–M4).** Reserve each replay in Redis before sending and persist its attempt, lease and replay budget in the same mutation. A crash after a reserved replay consumes that budget because the send may already have happened. The next recovery step probes, awaits manual action, or runs out its deadline. Same-key retries of FAILED/`not_applied` have their own explicit transition based on prior proof of non-application. Keep live key bindings through recovery and align terminal key, operation and response retention. Specify that an operator can adjudicate UNRESOLVED as well as UNKNOWN so the 409 response has a path forward.
3. **Dispatch and conservative probe policy (M3–M4).** Track queued or pending delivery separately from the due set. Sweep only UNKNOWN operations with neither a due entry nor an outstanding delivery. Reclaim stale pending entries and acknowledge jobs after the Redis update or a verified stale decision. Preserve strategy position and consecutive absence counts across restarts. Deny automatic unkeyed replay by default and cover late application in the mock bank. Validate expanded and redirected probe URLs against the original upstream, and limit persisted replay data to the configured encrypted body and explicitly allowed metadata.
4. **Status URLs and response semantics (M2–M3).** Make the 202 `Location` resolve to the token-protected admin listener through a configured status base URL. Define the status payload for probe- and operator-confirmed operations without an original response. Return a documented confirmation representation for repeated keyed calls in those cases. Use the same representation for `Prefer: wait`.
5. **Ledger and benchmark oracles (M3).** Keep one current outcome per operation in its creation-hour cohort, with atomic counter corrections for reopen and operator decisions. Keep transition events and replay counts separate. Include manual confirmations and failures in conservation. Report missing operation records, effects never applied, and unresolved calls as distinct metrics. For AC-2, verify every ambiguous R3 call receives the expected disposition and no replay occurred. Exact equality between unresolved calls and applied-but-unconfirmed effects requires a fault scenario in which only applied calls have ambiguous outcomes. Run that controlled scenario and separately report the mixed-fault workload, which can include ambiguous calls that never applied.
6. **Meaningful crash coverage (M5).** Give hooks deterministic workload fixtures, including same-point ordered pairs. Count a schedule as completed only when every requested crash fires and recovery reaches the check boundary. Target 22 singles plus 121 ordered pairs per seed, or 143 per seed. With three crash seeds as a planning assumption, the target is 429 clean schedules, plus dedicated mutant runs. Use an externally observed send or effect before durable acceptance to catch M2 even if the client never received an ID. Exercise M4 with a fault that defeats both initial scheduling and repair, or assert the scheduling obligation explicitly before repair, so a healthy sweep cannot mask the intended regression. Include a crash after a bank effect that would expose duplicate sends on a route without upstream deduplication for M1.
7. **kind and performance evidence (M6–M7).** Run the bank-isolation chaos scenario on a kind network setup that enforces NetworkPolicy. Validate the slow-bank and blocked-bank cases separately because a blocked connection can be provably `not_sent`. Measure happy-path p95 with and without Limbo at 500 requests/s and record achieved throughput, host, and AOF setting. The PRD’s 3 ms is a performance target. AC-5 requires reporting the measured value.

## File inventory and LOC

Each row estimates one checked-in file. LOC are point estimates of nonblank source, test, configuration, or documentation lines, including comments. Generated benchmark and crash reports, build outputs, and vendored dependencies are excluded. The plan itself is excluded. `go.sum` is counted as a checked-in file but excluded from LOC. `Start` is the first phase that needs the file, and later phases may extend it.

| Category | Files | Estimated LOC |
|---|---:|---:|
| Go and Lua implementation | 38 | 5,470 |
| Tests | 13 | 2,725 |
| Build, deployment and configuration | 17 | 1,285 |
| Documentation | 4 | 440 |
| **Total** | **72** | **9,920** |

| File | Start | Estimated LOC | Responsibility |
|---|---|---:|---|
| `go.mod` | M0 | 30 | Module and pinned direct dependencies |
| `go.sum` | M0 | — | Generated dependency checksums |
| `.gitignore` | M0 | 20 | Local, generated and secret files |
| `Makefile` | M0 | 105 | Build, test, benchmark, demo and chaos entry points |
| `Dockerfile` | M0 | 45 | Static multi-command builds and distroless runtime targets |
| `.github/workflows/ci.yml` | M0 | 105 | Lint, race, Redis, integration, smoke and dependency checks |
| `cmd/limbo/main.go` | M1 | 145 | Startup, listeners, workers and graceful shutdown |
| `cmd/ledgerbank/main.go` | M0 | 90 | Mock service configuration and startup |
| `cmd/naiveclient/main.go` | M0 | 125 | Direct baseline and demo client entry point |
| `cmd/limbo-explore/main.go` | M5 | 120 | Harness flags, execution and report exit code |
| `internal/config/config.go` | M1 | 220 | Typed YAML, strict decoding, defaults and route matching |
| `internal/config/validate.go` | M1 | 155 | Durations, status sets, credentials and policy validation |
| `internal/config/config_test.go` | M1 | 180 | Schema and policy edge cases |
| `internal/fsm/fsm.go` | M1 | 155 | State, events and guarded transitions |
| `internal/fsm/fsm_test.go` | M1 | 235 | Transition matrix and property checks |
| `internal/opstore/store.go` | M1 | 220 | Redis client, operation types and embedded script calls |
| `internal/opstore/read.go` | M2 | 170 | Operation lookup, filters, response data and history |
| `internal/opstore/dispatch.go` | M3 | 185 | Due batches, worker claims, acknowledgements and recovery |
| `internal/opstore/body.go` | M3 | 105 | Authenticated encryption and replay body lifecycle |
| `internal/opstore/body_test.go` | M3 | 100 | Ciphertext integrity, limits and TTL behavior |
| `internal/opstore/lua/begin.lua` | M1 | 95 | Atomic create, dedupe, lease and initial event |
| `internal/opstore/lua/transition.lua` | M1 | 160 | CAS, response writes, indexes, counters and events |
| `internal/opstore/lua/schedule.lua` | M3 | 40 | Schedule an eligible UNKNOWN |
| `internal/opstore/lua/move_due.lua` | M3 | 60 | Atomic due-to-stream dispatch |
| `internal/opstore/lua/sweep.lua` | M4 | 90 | Expired lease and missing dispatch reconciliation |
| `internal/opstore/store_integration_test.go` | M1 | 350 | Real-Redis state, durability, expiry and dispatch tests |
| `internal/proxy/handler.go` | M1 | 250 | Dedupe, begin, forwarding and outcome orchestration |
| `internal/proxy/forward.go` | M1 | 190 | HTTP timeouts, write evidence, replay inputs and resource limits |
| `internal/proxy/response.go` | M2 | 135 | Outcome classification, headers and client responses |
| `internal/proxy/handler_test.go` | M2 | 270 | HTTP contract, concurrent dedupe and send classification |
| `internal/admin/handler.go` | M2 | 210 | Token guard, status, manual resolution, health and ledger |
| `internal/admin/handler_test.go` | M2 | 165 | Authentication, state filters and manual audit |
| `internal/probe/http.go` | M3 | 140 | HTTP execution and found, absent or indeterminate matching |
| `internal/probe/template.go` | M3 | 160 | Allowlisted variables, URL expansion and host checks |
| `internal/probe/probe_test.go` | M3 | 210 | Policy, templates and host boundaries |
| `internal/sched/scheduler.go` | M3 | 100 | Due loop and bounded dispatch |
| `internal/sched/worker.go` | M3 | 225 | Strategy execution, persistence, backoff and ACK |
| `internal/sched/replay.go` | M3 | 140 | Replay eligibility, reservation and execution |
| `internal/sched/sweeper.go` | M4 | 105 | Lease and pending delivery recovery loop |
| `internal/sched/worker_test.go` | M3 | 240 | Probe, replay, exhaustion and recovery paths |
| `internal/ledger/ledger.go` | M3 | 105 | Outcome reporting and window aggregation |
| `internal/ledger/ledger_test.go` | M3 | 125 | Conservation, reopen and manual corrections |
| `internal/observe/metrics.go` | M7 | 130 | Prometheus metrics and instrumentation |
| `internal/failpoint/enabled.go` | M5 | 105 | Tagged crash hooks and mutant controls |
| `internal/failpoint/disabled.go` | M5 | 15 | Default stubs |
| `internal/ledgerbank/bank.go` | M0 | 200 | Effects, dedupe, lookup and benchmark instrumentation |
| `internal/ledgerbank/faults.go` | M0 | 105 | Seeded fault selection and injection |
| `internal/ledgerbank/bank_test.go` | M0 | 155 | Fault reproducibility and effect ground truth |
| `internal/explore/schedules.go` | M5 | 155 | Singles, ordered pairs, fixtures and mutant selection |
| `internal/explore/process.go` | M5 | 185 | Process launch, exit verification and restart |
| `internal/explore/oracle.go` | M5 | 210 | Cross-check client, proxy, Redis and bank evidence |
| `internal/explore/report.go` | M5 | 95 | Per-schedule and mutant reporting |
| `internal/explore/explore_test.go` | M5 | 240 | Schedule completeness and deliberately invalid evidence |
| `integration/limbo_test.go` | M2 | 330 | Running proxy, Redis and bank integration cases |
| `bench/main.go` | M0 | 220 | Benchmark flags, concurrency and workloads |
| `bench/report.go` | M0 | 155 | Comparisons, latency, effect metrics and seeded reports |
| `bench/report_test.go` | M3 | 125 | Counting and aggregation checks |
| `deploy/compose/compose.yaml` | M0 | 100 | Local proxy, Redis AOF and mock routes |
| `deploy/compose/limbo.yaml` | M1 | 115 | Local R1, R2 and R3 policies |
| `deploy/kind/kustomization.yaml` | M6 | 30 | Manifest assembly |
| `deploy/kind/redis.yaml` | M6 | 80 | StatefulSet, service and persistent volume |
| `deploy/kind/limbo-config.yaml` | M6 | 110 | Mounted sidecar policies |
| `deploy/kind/limbo-secret.yaml` | M6 | 30 | Demo secret template populated at deploy time |
| `deploy/kind/demo-app.yaml` | M6 | 105 | Application and sidecar, probes and resources |
| `deploy/kind/mock-bank.yaml` | M6 | 100 | Mock bank deployments and services for the three routes |
| `deploy/kind/networkpolicy.yaml` | M6 | 35 | Bank isolation fixture |
| `deploy/kind/demo.sh` | M6 | 120 | Cluster setup, image load, rollout and benchmark |
| `deploy/kind/chaos.sh` | M6 | 155 | Disruptions, assertions and cleanup |
| `README.md` | M7 | 140 | Quickstart, diagrams, results and limits |
| `docs/decisions.md` | M1 | 85 | Deviations from draft contracts and semantics |
| `docs/runbook.md` | M6 | 105 | Operations, chaos recovery and troubleshooting |
| `docs/results.md` | M7 | 110 | Recorded commands, seeds, environment and evidence |

## Release checks

| ID | Evidence to record |
|---|---|
| AC-1 | R1, 10,000 calls per seed, three seeds. Capture duplicates, missing operation records and unapplied effects separately. Record the direct baseline with the same fault workload. |
| AC-2 | R3 controlled scenario with an exact oracle and zero replays. Also publish the mixed-fault breakdown and R2 results. |
| AC-3 | Verified crash-hook coverage, schedule counts, violations, and four mutant outcomes. Preserve the seed, failpoint order and hit position for each failing schedule. |
| AC-4 | `make demo` on kind starts the cluster, deploys Limbo, runs the benchmark and prints the ledger. Preserve the kind chaos results with the run. |
| AC-5 | Direct and proxied latency distributions, requested and achieved throughput, host configuration and AOF mode. Record measured added p95 against the 3 ms target. |
| AC-6 | A hosted CI run for the release revision with lint, race tests, real-Redis Lua tests, integration tests and a harness smoke run. |
