# Limbo runbook

## Local operations

| Signal | Check | Action |
|---|---|---|
| Requests return 503 with `not_sent` | `/readyz`, Redis connectivity, and Redis AOF status | Restore Redis and retry the same key. |
| `limbo_unknown_current` grows | Look for probe errors, an upstream outage, or a stalled worker. Review `/v1/operations?state=unknown`. | Restore the lookup or upstream service. Review operations approaching their deadline. |
| `limbo_unresolved_current` is above zero (an operation became `UNRESOLVED`) | Inspect its transition history and confirm the effect through the operator's external evidence. | Call the manual resolve endpoint with a reason when the outcome is known. |
| A duplicate effect is reported | Compare the upstream references with the operation history and `unsafe_replays`. | Disable unsafe replay on the affected route. |

`GET /healthz` checks the process. `GET /readyz` checks Redis. The other admin endpoints require the bearer token. A manual decision is attributed to the configured admin token credential and requires an audit reason.

Operation lists are ordered by creation time, newest first. `CONFIRMED` and `FAILED` operation records and their detailed history expire after seven days. `UNRESOLVED` operations are kept until an operator resolves them, and the seven days start then. Sidecars also remove the expiry that older versions set on them, at startup and every minute. Older sidecars keep setting it, so finish an upgrade within seven days. The sweeper removes their index entries and backfills indexes for existing namespaces in batches during upgrades. The dead-letter stream retains approximately 10,000 entries. Each operation keeps its own history. Limbo no longer writes the shared `events` stream; after every sidecar is upgraded, `<namespace>events` can be deleted if nothing else reads it.

Limbo classifies a received upstream status using the route policy even if its body exceeds 1 MiB or cannot be read completely. For definitive outcomes, the client and a same-key retry receive the original status with a small JSON error explaining why the original body is unavailable.

```sh
curl -H "Authorization: Bearer $LIMBO_ADMIN_TOKEN" http://127.0.0.1:9090/v1/ledger
curl -H "Authorization: Bearer $LIMBO_ADMIN_TOKEN" http://127.0.0.1:9090/metrics
curl -X POST -H "Authorization: Bearer $LIMBO_ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"outcome":"confirmed","reason":"matched upstream statement"}' \
  "http://127.0.0.1:9090/v1/operations/$OPERATION_ID/resolve"
```

Prometheus counters reset with the proxy process. The Redis ledger tracks durable outcomes by creation-hour cohort, and the current unknown gauge is read from Redis. Resolution latency covers the age from first `UNKNOWN` until a terminal decision. The request latency histogram measures proxy-side handling, excluding the upstream round trip.

## Alerting

Load [`deploy/prometheus/alerts.yaml`](../deploy/prometheus/alerts.yaml) into Prometheus. It fires when a route has had `UNRESOLVED` operations for five minutes. The count comes from Redis, so it survives restarts and includes routes that are no longer in the policy. Prometheus needs the admin token to scrape `/metrics`. On a route with no key support or lookup, every ambiguous call ends here, so raise the threshold for it.

## Configuration

Set `LIMBO_REDIS_URL` to a `redis://` or `rediss://` URL when Redis needs credentials or TLS. It replaces `-redis`.

Set `LIMBO_STATUS_TOKEN` to give applications a token that can only read `GET /v1/operations/{id}`, the status URL in a 202 response. It must differ from the admin token. The response omits the transition history, which can hold operator notes.

Sidecars that share a namespace can run different policies during a rollout. One without an operation's route hands the job back every 500 ms until a sidecar with the route takes it or its deadline passes. For the first minute after a lease expires, it also leaves the recovery to sidecars that have the route. Sidecars from before this change still exhaust such operations, so upgrade them all before adding routes.

## Webhooks

A route's webhook receives a JSON body with `operation_id`, `route`, `state`, `version`, `reason`, `resolved_by` and `ts_ms` when an operation that was once `UNKNOWN` reaches `CONFIRMED`, `FAILED` or `UNRESOLVED`. Any 2xx response acknowledges it. Other results are retried after about 10 seconds and dropped, with a log line, after 24 hours. Delivery is at least once and can be out of order, so ignore any `version` that is not newer than the last one seen for that operation.

## Bulk reconciliation

Send up to 1,000 `key,outcome,reason` CSV rows, with no header row, to settle `UNKNOWN` or `UNRESOLVED` operations on one route:

```sh
curl -X POST -H "Authorization: Bearer $LIMBO_ADMIN_TOKEN" --data-binary @decisions.csv \
  "http://127.0.0.1:9090/v1/reconcile?route=blind"
```

The outcome is `confirmed` or `failed`. One invalid row rejects the whole file. Otherwise the response reports each row separately, and rows already decided are left alone. Decisions are final, so check the file first.

## Late effects

With `probe.recheck_after`, the ledger moves a late effect from `failed_not_applied` to `confirmed_recheck`. If the client retried the key before the recheck, Limbo leaves the newer attempt alone and does not detect the possible duplicate.

## kind and chaos

`make demo` uses cluster `limbo`, namespace `limbo-demo`, and kubeconfig `out/limbo-kind.kubeconfig`. It generates local demo credentials and keeps ports in the app pod. Environment variables `LIMBO_KIND_CLUSTER`, `LIMBO_KUBECONFIG` and `LIMBO_DEMO_CALLS` select the cluster, kubeconfig and workload size.

```sh
kubectl --kubeconfig out/limbo-kind.kubeconfig -n limbo-demo get pods,pvc
kubectl --kubeconfig out/limbo-kind.kubeconfig -n limbo-demo logs deploy/demo-app -c limbo
kubectl --kubeconfig out/limbo-kind.kubeconfig -n limbo-demo port-forward deploy/demo-app 8080:8080 9090:9090
```

`make chaos` forces the demo pod down after the bank records a charge, stops and starts Redis while the proxy stays up, applies a bank ingress deny policy, and injects a slow response. It checks effect counts, operation history, and recovery. Keep the test on the dedicated demo cluster. [kind node image and release notes](https://github.com/kubernetes-sigs/kind/releases/tag/v0.31.0)

## Redis durability

Compose and kind use AOF with `appendfsync always`. kind persists the AOF on a PVC. Switching to `everysec` changes the guarantee and can lose recent acknowledged mutations during Redis or host failure. Sidecar process-failure evidence does not establish recovery from loss of the Redis volume.
