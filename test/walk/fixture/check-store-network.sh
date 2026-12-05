#!/usr/bin/env bash
# Run against an installed bundled store with an enforcing CNI.
# Usage: check-store-network.sh SERVER_NAMESPACE RUN_NAMESPACE CURL_IMAGE@sha256:DIGEST
set -Eeuo pipefail
server_ns=${1:?server namespace required}
run_ns=${2:?run namespace required}
probe_image=${3:?pinned curl image required}
[[ $probe_image == *@sha256:* ]] || { echo 'Use a digest-pinned curl image.' >&2; exit 2; }
probe_name=store-network-$$
other_ns=oberth-store-denied-$$
store_ip=$(kubectl -n "$server_ns" get service oberth-store -o jsonpath='{.spec.clusterIP}')
[[ -n $store_ip && $store_ip != None ]]
if [[ $store_ip == *:* ]]; then store_ip="[$store_ip]"; fi
kubectl create namespace "$other_ns"
cleanup() {
    kubectl -n "$run_ns" delete pod "$probe_name" --ignore-not-found --wait=false >/dev/null
    kubectl -n "$server_ns" delete pod "$probe_name" --ignore-not-found --wait=false >/dev/null
    kubectl delete namespace "$other_ns" --wait=false >/dev/null
}
trap cleanup EXIT
# An enforcing CNI learns a new Pod's address after the Pod starts: kube-router
# rejects an allowed client for about a second. Each probe tries five times, one
# second apart, and stops at the first success; a denied client must fail all five.
# One output stream keeps CURL_EXIT last.
probe() {
    local namespace=$1 labels=$2 expected=$3 port=${4:-8200}
    local endpoint="https://$store_ip:$port/v1/sys/health"
    local overrides
    overrides=$(python3 - "$probe_image" "$endpoint" <<'PYJSON'
import json, sys
image, endpoint = sys.argv[1:]
print(json.dumps({"spec": {
    "automountServiceAccountToken": False,
    "securityContext": {"runAsNonRoot": True, "runAsUser": 65534,
                        "seccompProfile": {"type": "RuntimeDefault"}},
    "containers": [{"name": "probe", "image": image,
                    "command": ["sh", "-c", 'set +e; exec 2>&1; for attempt in 1 2 3 4 5; do curl -ksS --noproxy "*" --connect-timeout 5 --max-time 8 -o /dev/null "$1"; code=$?; [ "$code" = 0 ] && break; sleep 1; done; echo CURL_EXIT=$code; exit 0', "sh", endpoint],
                    "securityContext": {"allowPrivilegeEscalation": False,
                                        "readOnlyRootFilesystem": True,
                                        "capabilities": {"drop": ["ALL"]}}}]
}}))
PYJSON
)
    kubectl -n "$namespace" run "$probe_name" --image="$probe_image" --restart=Never \
        --labels="$labels" --overrides="$overrides"
    kubectl -n "$namespace" wait --for=jsonpath='{.status.phase}'=Succeeded "pod/$probe_name" --timeout=120s
    local output
    output=$(kubectl -n "$namespace" logs "$probe_name")
    printf '%s: %s\n' "$namespace" "$output"
    if [[ $expected == denied ]]; then
        [[ $output == *CURL_EXIT=7 || $output == *CURL_EXIT=28 ]] || {
            printf 'Denied client reached store (%s port %s).\n' "$namespace" "$port" >&2; return 1;
        }
    else
        [[ $output == *"CURL_EXIT=$expected" ]] || { echo 'Allowed client cannot reach store.' >&2; return 1; }
    fi
    kubectl -n "$namespace" delete pod "$probe_name" --wait=true >/dev/null
}
# Positive controls prove the listener and backup/run permissions work.
probe "$run_ns" '' 0
probe "$server_ns" 'app.kubernetes.io/name=oberth-backup' 0
# Sharing the server namespace alone grants no ingress permission.
probe "$server_ns" '' denied
# The run namespace can reach the API port only, never the cluster port.
probe "$run_ns" '' denied 8201
# A source with no egress policy is denied even with copied server labels.
# Enforcing CNIs may reject (7) or drop (28) a TCP connection.
probe "$other_ns" '' denied
probe "$other_ns" 'app=oberth' denied
# Recheck the listener after denials, ruling out a store outage.
probe "$run_ns" '' 0
