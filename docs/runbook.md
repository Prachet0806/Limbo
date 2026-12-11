# Limbo runbook

## Local operations

| Signal | Check | Action |
|---|---|---|
| Requests return 503 with `not_sent` | `/readyz`, Redis connectivity, and Redis AOF status | Restore Redis and retry the same key. |
| `limbo_unknown_current` grows | Look for probe errors, an upstream outage, or a stalled worker. Review `/v1/operations?state=unknown`. | Restore the lookup or upstream service. Review operations approaching their deadline. |
| An operation becomes `UNRESOLVED` | Inspect its transition history and confirm the effect through the operator's external evidence. | Call the manual resolve endpoint with a reason when the outcome is known. |
| A duplicate effect is reported | Compare the upstream references with the operation history and `unsafe_replays`. | Disable unsafe replay on the affected route. |

`GET /healthz` checks the process. `GET /readyz` checks Redis. The other admin endpoints require the bearer token. A manual decision is attributed to the configured admin token credential and requires an audit reason.

Operation lists are ordered by creation time, newest first. Terminal operation records and their detailed history expire after seven days. The sweeper removes their index entries and backfills indexes for existing namespaces in batches during upgrades. Shared event and dead-letter streams retain approximately 100,000 and 10,000 entries, respectively.

Limbo classifies a received upstream status using the route policy even if its body exceeds 1 MiB or cannot be read completely. For definitive outcomes, the client and a same-key retry receive the original status with a small JSON error explaining why the original body is unavailable.

```sh
curl -H "Authorization: Bearer $LIMBO_ADMIN_TOKEN" http://127.0.0.1:9090/v1/ledger
curl -H "Authorization: Bearer $LIMBO_ADMIN_TOKEN" http://127.0.0.1:9090/metrics
curl -X POST -H "Authorization: Bearer $LIMBO_ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"outcome":"confirmed","reason":"matched upstream statement"}' \
  "http://127.0.0.1:9090/v1/operations/$OPERATION_ID/resolve"
```

Prometheus counters reset with the proxy process. The Redis ledger tracks durable outcomes by creation-hour cohort, and the current unknown gauge is read from Redis. Resolution latency covers the age from first `UNKNOWN` until a terminal decision. The request latency histogram measures proxy-side handling, excluding the upstream round trip.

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
