#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
export MSYS_NO_PATHCONV=1
cluster=${LIMBO_KIND_CLUSTER:-limbo}
kubeconfig=${LIMBO_KUBECONFIG:-out/limbo-kind.kubeconfig}
node_image=${LIMBO_KIND_NODE_IMAGE:-kindest/node:v1.35.0@sha256:452d707d4862f52530247495d180205e029056831160e22870e37e3f6c1ac31f}
calls=${LIMBO_DEMO_CALLS:-1000}
mkdir -p "$(dirname "$kubeconfig")"

if ! kind get clusters | grep -Fxq "$cluster"; then
    kind create cluster --name "$cluster" --image "$node_image" --kubeconfig "$kubeconfig" --wait 120s
else
    kind export kubeconfig --name "$cluster" --kubeconfig "$kubeconfig"
fi

case "$(docker exec "$cluster-control-plane" uname -m)" in
    x86_64) platform=linux/amd64 ;;
    aarch64) platform=linux/arm64 ;;
    *) printf 'Unsupported kind node architecture\n' >&2; exit 1 ;;
esac
for entry in proxy:limbo ledgerbank:ledgerbank bench:bench; do
    docker build --build-arg "GO_IMAGE=${LIMBO_GO_IMAGE:-golang:1.26.12-alpine}" \
        --build-arg "COMMAND=${entry#*:}" --platform "$platform" --provenance=false \
        -t "limbo-dev/${entry%:*}:local" .
done
docker image inspect redis:7.4-alpine >/dev/null 2>&1 || docker pull redis:7.4-alpine
archive="out/kind-$cluster-images.tar"
mkdir -p out
docker image save --platform "$platform" -o "$archive" redis:7.4-alpine \
    limbo-dev/proxy:local limbo-dev/ledgerbank:local limbo-dev/bench:local
kind load image-archive --name "$cluster" "$archive"

kube() { kubectl --kubeconfig "$kubeconfig" --context "kind-$cluster" "$@"; }
ns() { kube -n limbo-demo "$@"; }
kube apply -f deploy/kind/namespace.yaml
if ! ns get secret limbo-demo-credentials >/dev/null 2>&1; then
    ns create secret generic limbo-demo-credentials \
        --from-literal="LIMBO_ADMIN_TOKEN=$(openssl rand -hex 24)" \
        --from-literal="LIMBO_BODY_KEY=$(openssl rand -base64 32)"
fi
kube apply -k deploy/kind
for deployment in bank bank-lookup bank-blind demo-app; do
    ns rollout restart "deployment/$deployment"
done
ns rollout status statefulset/redis --timeout=120s
for deployment in bank bank-lookup bank-blind demo-app; do
    ns rollout status "deployment/$deployment" --timeout=120s
done
ns exec redis-0 -- redis-cli CONFIG GET appendonly appendfsync

case "${1:-}" in
  --deploy-only) exit 0 ;;
  "") ;;
  *) printf 'Usage: %s [--deploy-only]\n' "$0" >&2; exit 2 ;;
esac
run="kind-$(date +%s)-"
for entry in bank:bank lookup:bank-lookup blind:bank-blind; do
    route=${entry%:*}
    bank=${entry#*:}
    printf '\n%s route\n' "$route"
    report=$(ns exec deploy/demo-app -c app -- /bin/limbo \
        -url "http://127.0.0.1:8080/$route/v1/charges" -effects "http://$bank:8070/debug/effects" \
        -calls "$calls" -concurrency 50 -prefix "$run" -keyed -retries 0)
    printf '%s\n' "$report"
    grep -Eq '"duplicate_effects":[[:space:]]*0([,}]|$)' <<<"$report"
    grep -Eq '"applied_operations":[[:space:]]*[1-9]' <<<"$report"
done
for ((attempt=0; attempt<50; attempt++)); do
    ledger=$(ns exec deploy/demo-app -c app -- /bin/limbo -admin -request http://127.0.0.1:9090/v1/ledger)
    if grep -q '^status=200' <<<"$ledger" && ! grep -Eq '"non_terminal":[[:space:]]*[1-9]' <<<"$ledger"; then
        printf '%s\n' "$ledger"
        exit 0
    fi
    sleep 1
done
printf 'Demo ledger did not quiesce: %s\n' "$ledger" >&2
exit 1
