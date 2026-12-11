#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
export MSYS_NO_PATHCONV=1
cluster=${LIMBO_KIND_CLUSTER:-limbo}
kubeconfig=${LIMBO_KUBECONFIG:-out/limbo-kind.kubeconfig}
context=${LIMBO_KUBECONTEXT:-kind-$cluster}
prefix="chaos-$(date +%s)-"
bank=http://bank:8070
proxy=http://127.0.0.1:8080/bank/v1/charges
status=http://127.0.0.1:9090
policy=deploy/kind/networkpolicy.yaml

k() { kubectl --kubeconfig "$kubeconfig" --context "$context" -n limbo-demo "$@"; }
app() { k exec deploy/demo-app -c app -- /bin/limbo "$@"; }
post() { app -request "$proxy" -method POST -key "$1" -request-timeout 12s; }
delay() { app -request "$bank/debug/delay?duration=$1" -method POST | grep -q '^status=204'; }
assert() { grep -q "$2" <<<"$1" || { printf 'Expected %s. Received %s\n' "$2" "$1" >&2; return 1; }; }
operation_id() { sed -n '1s/.* id=\([A-Za-z0-9]*\).*/\1/p' <<<"$1"; }
lookup() { app -request "$bank/v1/charges?client_ref=$1"; }
effects() {
    local response
    response=$(lookup "$1") || return
    assert "$response" '^status=200' || return
    { grep -o '"client_ref"' <<<"$response" || true; } | wc -l | tr -d '[:space:]'
}
read_operation() { app -admin -request "$status/v1/operations/$1"; }
await_app() {
    for ((attempt=0; attempt<60; attempt++)); do
        if app -request "$status/readyz" -request-timeout 1s 2>/dev/null | grep -q '^status=204'; then return 0; fi
        sleep 0.5
    done
    printf 'Demo pod did not become ready\n' >&2
    return 1
}
await_effect() {
    for ((attempt=0; attempt<40; attempt++)); do
        if [ "$(effects "$1")" = 1 ]; then return 0; fi
        sleep 0.1
    done
    printf 'No effect recorded for %s\n' "$1" >&2
    return 1
}
await_confirmation() {
    [ -n "$1" ]
    for ((attempt=0; attempt<60; attempt++)); do
        local state
        state=$(read_operation "$1")
        if grep -q '"state":"CONFIRMED"' <<<"$state"; then printf '%s\n' "$state"; return 0; fi
        sleep 0.25
    done
    printf 'No confirmation for %s. Last response: %s\n' "$1" "$state" >&2
    return 1
}
cleanup() {
    k delete networkpolicy isolate-demo-bank --ignore-not-found >/dev/null 2>&1 || true
    if [ "$(k get statefulset redis -o jsonpath='{.spec.replicas}' 2>/dev/null || true)" = 0 ]; then
        k scale statefulset redis --replicas=1 >/dev/null 2>&1 || true
    fi
    delay 0s >/dev/null 2>&1 || true
}
trap cleanup EXIT

# Kill the pod after the bank records a charge and before the delayed response.
delay 12s
key="${prefix}killed"
old_pod=$(k get pod -l app=demo-app -o jsonpath='{.items[0].metadata.name}')
post "$key" >"out/$prefix-killed.txt" 2>&1 &
request_job=$!
await_effect "$key"
k delete pod "$old_pod" --force --grace-period=0
wait "$request_job" || true
k rollout status deploy/demo-app --timeout=120s
await_app
delay 0s
response=$(post "$key")
recovered_id=$(operation_id "$response")
state=$(await_confirmation "$recovered_id")
assert "$state" '"to":"UNKNOWN"'
assert "$state" '"reason":"lease_expired"'
[ "$(effects "$key")" = 1 ]
printf 'PASS sidecar kill: lease expired through UNKNOWN, one effect\n'

# Hold Redis down until a fail-closed client request is observed.
k scale statefulset redis --replicas=0
for ((attempt=0; attempt<60; attempt++)); do
    if ! k get pod redis-0 >/dev/null 2>&1; then break; fi
    sleep 1
done
if k get pod redis-0 >/dev/null 2>&1; then printf 'Redis did not stop\n' >&2; exit 1; fi
assert "$(app -request "$status/healthz")" '^status=204'
assert "$(app -request "$status/readyz")" '^status=503'
response=$(post "${prefix}redis-down")
assert "$response" '^status=503 outcome=not_sent'
[ "$(effects "${prefix}redis-down")" = 0 ]
k scale statefulset redis --replicas=1
k rollout status statefulset/redis --timeout=120s
k rollout status deploy/demo-app --timeout=120s
await_app
assert "$(read_operation "$recovered_id")" '"state":"CONFIRMED"'
[ "$(effects "$key")" = 1 ]
printf 'PASS Redis restart: unavailable request never forwarded, AOF state retained\n'

# The default kind CNI must prove it actually enforces the deny policy.
assert "$(app -request "$bank/healthz")" '^status=204'
delay 12s
partition_key="${prefix}partition-applied"
post "$partition_key" >"out/$prefix-partition.txt" 2>&1 &
partition_job=$!
await_effect "$partition_key"
k apply -f "$policy"
isolated=false
for ((attempt=0; attempt<20; attempt++)); do
    if ! app -request "$bank/healthz" -request-timeout 500ms >/dev/null 2>&1; then isolated=true; break; fi
    sleep 0.5
done
[ "$isolated" = true ]
blocked=$(post "${prefix}partition-blocked")
assert "$blocked" '^status=\(202 outcome=unknown\|503 outcome=not_sent\)'
wait "$partition_job"
partition_response=$(cat "out/$prefix-partition.txt")
assert "$partition_response" '^status=202 outcome=unknown'
sleep "${LIMBO_PARTITION_SECONDS:-20}"
k delete -f "$policy"
for ((attempt=0; attempt<40; attempt++)); do
    if app -request "$bank/healthz" -request-timeout 500ms 2>/dev/null | grep -q '^status=204'; then break; fi
    sleep 0.25
done
assert "$(app -request "$bank/healthz")" '^status=204'
delay 0s
state=$(await_confirmation "$(operation_id "$partition_response")")
assert "$state" '"state":"CONFIRMED"'
[ "$(effects "$partition_key")" = 1 ]
[ "$(effects "${prefix}partition-blocked")" -le 1 ]
printf 'PASS bank partition: traffic interrupted then restored (%s)\n' "$(head -n1 <<<"$blocked")"

# A response past the route timeout is ambiguous even though the bank applied it.
delay 12s
response=$(post "${prefix}slow")
assert "$response" '^status=202 outcome=unknown'
delay 0s
state=$(await_confirmation "$(operation_id "$response")")
assert "$state" '"state":"CONFIRMED"'
[ "$(effects "${prefix}slow")" = 1 ]
printf 'PASS slow bank: 202 resolved with one effect\n'
