# Shell helpers for running one method by hand (see "Applying a method by hand" in experiments/README.md).
# Source it at the top of every code block, in bash, on the core node:
#
#   source "$MEC_REPO/deploy/final/env.sh"
#
# MEC_REPO is the path of this checkout; if it is unset it is derived from the location of this file.
# The UE host settings come from experiments/campaign.yaml; export UE_HOST, UE_REPO or TOKEN_FILE first to override them.
# The helpers that run on the UE host call its own `.venv/bin/python` explicitly, so no venv has to be active for them.
# Anything else that runs Python on core needs `source .venv/bin/activate` first (the README shows it where needed).

export MEC_REPO="${MEC_REPO:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}"
_cfg() { sed -n "s/^$1:[[:space:]]*//p" "$MEC_REPO/experiments/campaign.yaml" | head -1; }
export UE_HOST="${UE_HOST:-$(_cfg ue_host)}"          # ue_host in experiments/campaign.yaml
export UE_REPO="${UE_REPO:-$(_cfg ue_project)}"       # ue_project: this checkout on the UE host
export TOKEN_FILE="${TOKEN_FILE:-$(_cfg token)}"      # token file (the same path is expected on core)
unset -f _cfg
export KUBECONFIG="${KUBECONFIG:-/etc/rancher/k3s/k3s.yaml}"
export NS=services APP=mec-placement-pedestrian-detection
export A=http://127.0.0.1:18086                       # offloader admin API (needs the port-forward)
export TOKEN="$(cat "$TOKEN_FILE" 2>/dev/null)"
export H="Authorization: Bearer $TOKEN"
export UE="ssh -o BatchMode=yes -o ConnectTimeout=10 $UE_HOST"

cd "$MEC_REPO" || return 1

# ---------------------------------------------------------------- offloader
offloader_status() {
  curl -s -H "$H" $A/status | jq '{mode, sites: (.sites | map_values({active_route, local_ready_endpoints, core_ready_endpoints}))}'
}
offloader_local() {   # all sites back to LOCAL (always do this before deleting an arm)
  curl -s -X POST -H "$H" -H 'Content-Type: application/json' -d '{"mode":"local-only"}' $A/reset | jq .
}
offloader_vertical() {   # only after the core_pool gate passed
  curl -s -X POST -H "$H" -H 'Content-Type: application/json' -d '{"mode":"vertical"}' $A/mode | jq .
  offloader_status
}
core_pool() {   # core_pool <replicas> <accepted core_ready_endpoints regex>   e.g.  core_pool 0 '0'   core_pool 3 '3|4|5|6'
  local n="$1" ok="$2" i v good=0
  offloader_local
  kubectl -n $NS scale deployment/$APP-core --replicas="$n"
  if [ "$n" = 0 ]; then
    kubectl -n $NS wait --for=delete pod -l app=$APP-core --timeout=180s 2>/dev/null || true
  else
    kubectl -n $NS rollout status deployment/$APP-core --timeout=180s
    kubectl -n $NS get pods -l app=$APP-core -o wide
  fi
  for i in $(seq 1 90); do
    v=$(curl -s -H "$H" $A/status | jq -r '[.sites[].core_ready_endpoints]|unique|join(",")')
    if [[ "$v" =~ ^($ok)$ ]]; then good=1; break; fi
    sleep 2
  done
  [ "$good" = 1 ] || echo "TIMEOUT: expected core_ready_endpoints in ($ok) at every site. A managed pod running on core-5g counts as a Core endpoint: scale the managed Deployment to 0, wait for the pod to go, and repeat."
  offloader_status
}

# ---------------------------------------------------------------- workload
arm_delete() {   # remove the previous arm (HPAs, managed Deployment, Service, anchors)
  kubectl -n $NS delete hpa/$APP-baseline hpa/$APP-proposed hpa/$APP-cross-slo-hpa hpa/$APP-cross-cpu-hpa deployment/$APP service/$APP \
    deployment/$APP-anchor-gnb-1 deployment/$APP-anchor-gnb-2 deployment/$APP-anchor-gnb-3 \
    --ignore-not-found=true --cascade=foreground --wait=true --timeout=180s
  kubectl -n $NS wait --for=delete pod -l app=$APP --timeout=180s 2>/dev/null || true
}
anchors_ready() {
  local n; for n in 1 2 3; do kubectl -n $NS rollout status deployment/$APP-anchor-gnb-$n --timeout=180s; done
}
routing_check() {
  kubectl -n $NS get svc $APP -o jsonpath='{.spec.trafficDistribution}{"\n"}'
  kubectl -n $NS get pods -o wide
}
managed_warn() {   # managed pods must not exist while the Core gate runs
  kubectl -n $NS get pods -l mec-replica=managed --no-headers 2>/dev/null | grep -q . \
    && echo "WARNING: managed pods exist. Run: kubectl -n $NS scale deployment/$APP --replicas=0 && kubectl -n $NS wait --for=delete pod -l mec-replica=managed --timeout=120s"
  return 0
}
seed_managed() {   # joint only: an HPA does not act at 0 replicas, so scale to the HPA minimum (1) after the gate
  kubectl -n $NS scale deployment/$APP --current-replicas=0 --replicas=1
  kubectl -n $NS rollout status deployment/$APP --timeout=240s
  kubectl -n $NS get pods -o wide
}
wait_metric() {   # wait_metric <external metric name>
  local i
  for i in $(seq 1 15); do
    kubectl get --raw /apis/external.metrics.k8s.io/v1beta1/namespaces/$NS/$1 | jq -e '.items[0].value' && return 0
    sleep 3
  done
  echo "metric $1 not available"; return 1
}

# ---------------------------------------------------------------- UE host
ue_run() {   # ue_run <scenario>/<arm>   e.g.  ue_run mobility/default-scheduler-local   (blocks for the whole schedule)
  local sc="${1%/*}" arm="${1##*/}" src="deploy/final/$1/ue-payload.json" port
  [ -f "$src" ] || { echo "no such payload: $src" >&2; return 1; }
  export CAMP="manual_${sc}_$(date -u +%Y%m%dT%H%M%SZ)"
  echo "$CAMP" > /tmp/final-camp
  if [ "$sc" = scaling ]; then
    # no offloader: send straight to the workload NodePort
    port=$(kubectl -n $NS get svc $APP -o jsonpath='{.spec.ports[0].nodePort}')
    jq --arg c "$CAMP" --arg p "$port" '.campaign=$c | .site_urls |= with_entries(.value |= sub("NODEPORT";$p))' "$src" > /tmp/ue-payload.json
  elif [[ "$arm" == *-local ]]; then
    # The final -local runs went through the Envoy ingress too (results/*/*-local/run.json: ports 3180x),
    # but the rendered payload has a NODEPORT placeholder. Take the URLs of the -vertical sibling.
    jq --arg c "$CAMP" --slurpfile v "deploy/final/$sc/${arm%-local}-vertical/ue-payload.json" \
      '.campaign=$c | .site_urls=$v[0].site_urls' "$src" > /tmp/ue-payload.json
  else
    jq --arg c "$CAMP" '.campaign=$c' "$src" > /tmp/ue-payload.json
  fi
  if grep -q NODEPORT /tmp/ue-payload.json; then echo "NODEPORT placeholder left in /tmp/ue-payload.json" >&2; return 1; fi
  echo "campaign: $CAMP"
  $UE "cd $UE_REPO && sudo -n .venv/bin/python -m experiments.campaign_ue check" < /tmp/ue-payload.json \
    && $UE "cd $UE_REPO && sudo -n .venv/bin/python -u -m experiments.campaign_ue run" < /tmp/ue-payload.json
}
ue_stop() {   # ue_stop <arm folder name>   abort the running UE workload
  $UE "cd $UE_REPO && sudo -n .venv/bin/python -m experiments.campaign_ue stop --campaign $(cat /tmp/final-camp) --method $1"
}
ue_collect() {
  local c; c=$(cat /tmp/final-camp); mkdir -p results
  rsync -a "$UE_HOST:$UE_REPO/results/$c/" "results/$c-ue/" && echo "collected: results/$c-ue"
}
