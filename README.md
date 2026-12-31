# Limbo

[![CI](https://github.com/Prachet0806/Limbo/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Prachet0806/Limbo/actions/workflows/ci.yml)

A timeout is an unknown outcome. Limbo is a Go sidecar that records the operation before forwarding a side-effecting HTTP request, then uses a declared lookup, a keyed replay, or an operator decision to resolve ambiguity.

On the three 10,000-call keyed runs, naive retries produced 962, 991, and 972 duplicate effects. Limbo produced zero in every run. The blind route reported 976, 1,019, and 990 unresolved operations. [Full results](docs/results.md)

![Terminal replay of the release benchmark: zero Limbo duplicates on every route and seed](docs/assets/benchmark.svg)

**Latency cost:** Limbo added 25.05 ms at p95 at 500 requests/s (24 to 29 ms over three runs), against a 3 ms target. It waits for Redis to flush each write to its append-only file (`appendfsync always`) before forwarding. A looser fsync setting shortens that wait, but a Redis crash could then lose the record that prevents a duplicate. [Latency details](docs/results.md#happy-path-latency)

## Run the demo

With Docker, kind, kubectl, Bash, OpenSSL, and Make installed:

```sh
make demo
make chaos
```

The demo creates its own kind cluster and kubeconfig, runs three workloads from the app container through the loopback sidecar, and prints the outcome ledger. The [runbook](docs/runbook.md) covers the test environment and the fault scenarios.

```sh
make compose-up   # local sidecar proxy on 127.0.0.1:8080
make qualify      # all 27 workload cases and the latency comparison
make explore      # three-seed crash matrix and deliberate regressions
```

The last two commands require Go 1.25 or newer. [Release results and methodology](docs/results.md) · [M0–M5 milestone evidence](docs/milestone-verification.md)

### Real APIs in test mode

Both demos send 100 calls through Limbo while a proxy randomly drops 30% of the API's replies. They then ask the API directly how many effects exist, and fail unless every call is confirmed and took effect exactly once. They need Go and your own test-mode key, and refuse live keys.

| Demo | Sends | Needs |
|---|---|---|
| `make razorpay-demo` | 1-rupee refunds of one test payment | `RAZORPAY_TEST_KEY=key_id:key_secret`, and a captured test payment with at least 100 rupees left to refund. Paying a test payment link creates one. |
| `make stripe-demo` | Payments | `STRIPE_SECRET_KEY` |

Razorpay does not document how long it remembers a refund key, so its [policy](demo/razorpay/policy.yaml) stops replaying after 15 minutes.

Stripe can forget an idempotency key once it is 24 hours old, and a replay after that would be a new payment. Limbo cannot replay without the encrypted request body it stored, so the [Stripe policy](demo/stripe/policy.yaml) deletes that body 12 hours after the first send. Anything still unknown goes to an operator.

## Make a request

```sh
curl -i http://127.0.0.1:8080/bank/v1/charges \
  -H 'Idempotency-Key: demo-payment-1' \
  -H 'Content-Type: application/json' \
  -d '{"client_ref":"demo-payment-1"}'
```

An ambiguous result returns HTTP 202, the operation ID, a status URL, and a retry interval. Send `Prefer: wait=2` to allow a short resolution window before 202. Limbo caps that opt-in window at five seconds. After Redis accepts an operation, the upstream attempt uses the route timeout even if the client disconnects. Repeating the same key and request returns the current result. The demo mock lookup uses the idempotency key as its client reference.

## How it works

```mermaid
flowchart LR
    app[Application] -->|HTTP and idempotency key| proxy[Limbo sidecar]
    proxy -->|Persist before send| redis[(Redis AOF)]
    proxy -->|Forward| upstream[Upstream API]
    redis -->|Due set and stream| worker[Probe and replay workers]
    worker -->|Lookup or permitted replay| upstream
    worker -->|Compare state, attempt and version| redis
    redis --> admin[Status, audit and ledger API]
```

```mermaid
stateDiagram-v2
    [*] --> INFLIGHT: durable begin
    INFLIGHT --> CONFIRMED: success
    INFLIGHT --> FAILED: definitive outcome
    INFLIGHT --> UNKNOWN: ambiguous result or expired lease
    UNKNOWN --> CONFIRMED: lookup or operator confirms
    UNKNOWN --> FAILED: authoritative absence or operator decision
    UNKNOWN --> INFLIGHT: guarded replay
    UNKNOWN --> UNRESOLVED: deadline or attempts exhausted
    UNRESOLVED --> CONFIRMED: operator confirms
    UNRESOLVED --> FAILED: operator decision
    FAILED --> INFLIGHT: same-key retry after proven non-application
    FAILED --> CONFIRMED: recheck finds a late effect
```

## Guarantees and limits

- Redis durably records an attempt before upstream forwarding in the AOF-always configuration. A dead owner's lease expires into `UNKNOWN`, and state updates compare the attempt and version.
- A route can resolve automatically when its upstream honors keys or provides a suitable lookup. The blind route keeps ambiguous calls visible and moves them to `UNRESOLVED` for review.
- An unkeyed replay needs explicit permission and authoritative absence. If the original effect appears late, an unkeyed replay can duplicate it. The ledger records those replay reservations separately.
- Limbo requires standalone Redis. Its Lua scripts access dynamically derived keys, so Redis Cluster is unsupported. Limbo speaks HTTP/1.1. Request bodies are forwarded and replayed unchanged, but `{{.Body...}}` probe templates need JSON. It uses a separate token-protected admin listener. Redis loss beyond the configured AOF window, multi-region failover, and per-tenant isolation are outside the v1 guarantee.

## Optional route settings

| Setting | Effect |
|---|---|
| `upstream.idle_timeout` | Closes unused upstream connections after this long. The default is 30s. Keep it below the upstream's or load balancer's own idle timeout. |
| `upstream.credential_env` | Names the environment variable that holds the credential for lookups and replays. The original call keeps the client's own `Authorization` header. |
| `upstream.credential_scheme` | `bearer`, the default, or `basic` for a credential in the form `user:password`. |
| `body.ttl` | How long the encrypted body is kept, counted from the first send. Replays stop when it is gone, so keep it well below the time the upstream remembers a key. The default is 12h. |
| `resolve.max_replays` | How many replays one operation gets in total. `key_replay` uses them up, with a growing delay between them, before the next strategy runs. |
| `body.headers` | Lists request headers that a replay repeats, such as an API version. They are encrypted with the body. |
| `probe.recheck_after` | Repeats the lookup once after an operation is declared absent. A late effect moves it from `FAILED` to `CONFIRMED`. Requires `absence: authoritative`. |
| `webhook: {url, credential_env}` | Posts the final outcome of every operation that was once `UNKNOWN`. |

The [runbook](docs/runbook.md) covers Redis credentials, the read-only status token, webhooks and bulk reconciliation.

See the [Compose route policy](deploy/compose/limbo.yaml) for a keyed route, a lookup-only route, and a route with neither upstream capability. The [implementation plan](docs/implementation-plan.md) records the release gates.
