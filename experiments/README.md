# Experiments

How to set up the testbed and run the experiments of the thesis. To only install
the SLO HPA and the mobility scheduler, see the [main README](../README.md). All
paths are relative to the repository root.

Code for my undergraduate thesis: SLO-based scaling and user mobility-aware
placement on a Kubernetes cluster in a 5G Standalone two-tier MEC testbed
(Open5GS + UERANSIM, K3s).

The application is a pedestrian detection service (YOLO11n, ONNX Runtime). It
runs on the AN-MEC nodes next to each gNB (`gnb1`, `gnb-2`, `gnb-3`) and on the
CN-MEC node (`core-5g`). Two things are compared against plain Kubernetes:

- **Scaling**: an HPA that scales on the p90 response time reported by the UEs,
  instead of the usual CPU utilization HPA.
- **Placement**: a mobility scheduler and descheduler that place Pods on the node
  where the requests come from, instead of the default scheduler.

## Parameters

These are the defaults in the code, so the run scripts use them without extra
flags.

| Parameter | Value | Set in |
|---|---|---|
| SLO (p90 response time) | 150 ms | `autoscaler/autoscaler.yaml` |
| Internal latency target (`rt_target_factor` 0.8) | 120 ms | `autoscaler/autoscaler.yaml` |
| Latency floor L0 (`latency_floor_fraction` 0.4) | 60 ms | `autoscaler/autoscaler.yaml` |
| CPU HPA target (baseline) | 80 % of requests | `autoscaler/autoscaler.yaml` |
| Scale-down stabilization, rate | 60 s, 1 Pod per 15 s | `autoscaler/autoscaler.yaml` |
| One-way inter-node delay | 5 ms | `experiments/profiles.py` |
| Descheduler interval | 30 s | `experiments/profiles.py` |
| Descheduler minimum score improvement | 0.05 | `config.yaml` |
| Minimum request rate for placement scoring (`q_min`) | 1 request/s | `config.yaml` |
| Maximum telemetry age | 15 s | `config.yaml` |

The placement experiment has no HPA, so the latency target and floor do not apply
to it.

## Placement score

An AN-MEC node scores its share of requests minus its share of dynamic replicas,
`q_i / sum(q) - r_i / R`. The CN-MEC node receives no requests of its own, so it
inherits the demand that the AN-MEC nodes cannot hold:
`sum_i max(0, q_i / sum(q) - Fit_i / R) - r_core / R`, where `Fit_i` is the number
of replicas node `i` already has plus the number that still fit in its free CPU
and memory. Capacity filtering and an 80 % CPU saturation guard apply before
scoring.

## Layout

```
apps/pedestrian-detection/   the application (Flask + Gunicorn + ONNX Runtime)
autoscaler/                  HPA policy defaults (SLO, CPU target, replica bounds), read when manifests are rendered
placement/                   mobility scheduler and descheduler (Go)
collector/                   UE Collector, receives response times from the UEs
telemetry/                   Prometheus, Node Exporter, Grafana, Prometheus Adapter
offloader/                   vertical offloading to CN-MEC (Envoy + xDS)
benchmark/                   request client that runs on the UE host
experiments/                 campaign runner (phases, UE movement, data collection)
utils/                       helpers used by the campaign (tc delay, UE lifecycle, sampling, plots)
open5gs/                     changes on top of the base Open5GS testbed
deploy/final/                rendered manifests for every experiment and method, and env.sh (shell helpers)
results/                     data from the final runs used in the thesis
```

## Testbed

The base 5G testbed is
[rayhanegar/Open5GS-Testbed](https://github.com/rayhanegar/Open5GS-Testbed)
(K3s + Calico). What I added on top of it is in `open5gs/`. The UEs run on a
separate host outside the cluster with UERANSIM `nr-ue`.

Images are pushed to the in-cluster registry at `10.34.211.140:30500`. Change
the addresses in the manifests and in `experiments/*.yaml` if your setup is
different.

## Setup

Everything below runs on the core node, from the repo root, unless it says
otherwise. Commands that run Python start with `source .venv/bin/activate`, so
they use the project environment and not the system Python (`pip install`
outside a venv fails on current distributions).

### Checkouts and Python environment

Clone this repository on the core node and on the UE host (the host set as
`ue_host` in `experiments/campaign.yaml`, which needs passwordless SSH and
`sudo`). On the UE host the clone has to be at the `ue_project` path from that
file, and both checkouts must be on the same commit: `run.sh check` stops with
`core and UE project revisions differ` otherwise (`git pull --ff-only` on both
fixes it). The private UE inventory goes into `.private/` of the UE checkout (see
"UEs").

Set the checkout path once. Every later block starts with
`source "$MEC_REPO/deploy/final/env.sh"`, which sets the cluster, UE host and
token variables, goes to the repo root, and defines the helper functions used
in "Applying a method by hand", so a block works from any directory and in any
terminal:

```bash
echo 'export MEC_REPO=/path/to/5g-scaling-placement-controller' >> ~/.bashrc
source ~/.bashrc
```

Clone it on the UE host, then create `.venv` on both machines (`run.sh setup`
does both; the UE host needs the clone first):

```bash
source "$MEC_REPO/deploy/final/env.sh"
$UE "git clone https://github.com/yogarn/5g-scaling-placement-controller.git $UE_REPO"
bash experiments/run.sh setup
```

### Images

The application needs the ONNX model first. The export tools are heavy
(PyTorch), so they go in their own venv:

```bash
source "$MEC_REPO/deploy/final/env.sh"
python3 -m venv .venv-export
source .venv-export/bin/activate
pip install torch torchvision --index-url https://download.pytorch.org/whl/cpu
pip install -r apps/pedestrian-detection/requirements-export.txt
python apps/pedestrian-detection/export_model.py --weights yolo11n.pt --size 320
deactivate
docker build -t localhost:30500/pedestrian-detection:latest apps/pedestrian-detection
docker push localhost:30500/pedestrian-detection:latest
```

The manifests pin the application image by digest (`sha256:5245d82f...`). If you
build your own, replace that digest in `offloader/core-backend.yaml` and in the
`*-workload.yaml` files under `deploy/final/`.

The scheduler, collector and offloader (build the last two from the repo root):

```bash
source "$MEC_REPO/deploy/final/env.sh"
docker build -t localhost:30500/placement-controller:latest placement
docker build -f collector/Dockerfile -t localhost:30500/ue-telemetry-collector:latest .
docker build -f offloader/Dockerfile -t localhost:30500/vertical-offloader:latest .
for i in placement-controller ue-telemetry-collector vertical-offloader; do docker push localhost:30500/$i:latest; done
```

### Platform

Namespaces and the token Secret. The token file (`token:` in
`experiments/campaign.yaml`) must be a single non-empty line with the same
content as the token on the UE host. `env.sh` expects it at the same path on
core (set `TOKEN_FILE` before sourcing it if it is somewhere else):

```bash
source "$MEC_REPO/deploy/final/env.sh"
kubectl apply -f telemetry/00-namespace.yaml
kubectl get namespace services >/dev/null 2>&1 || kubectl create namespace services
kubectl -n placement get secret ue-telemetry-token >/dev/null 2>&1 || \
  kubectl -n placement create secret generic ue-telemetry-token --from-file=token="$TOKEN_FILE"
```

Monitoring and the UE Collector. Do not apply `collector/prometheus-scrape.yaml`:
it is a snippet to merge, and the same scrape jobs are already in
`telemetry/03-prometheus.yaml`.

```bash
source "$MEC_REPO/deploy/final/env.sh"
kubectl apply -f telemetry/01-node-exporter.yaml
kubectl apply -f telemetry/03-prometheus.yaml
kubectl -n placement rollout status deployment/placement-prometheus --timeout=180s
kubectl apply -f telemetry/05-prometheus-adapter.yaml
kubectl -n placement rollout status deployment/prometheus-adapter --timeout=180s
kubectl apply -f collector/manifest.yaml
kubectl -n placement rollout status deployment/ue-telemetry --timeout=180s
kubectl get apiservice v1beta1.external.metrics.k8s.io
```

Scheduler, offloader, Core backend and Envoy ingress, in this order. The scaling
experiment does not use any of these:

```bash
source "$MEC_REPO/deploy/final/env.sh"
kubectl apply -f placement/deploy.yaml
kubectl -n placement rollout status deployment/placement-controller --timeout=180s
kubectl apply -f offloader/manifest.yaml
kubectl -n placement rollout status deployment/vertical-offloader --timeout=180s
kubectl apply -f offloader/core-backend.yaml
kubectl -n $NS scale deployment/$APP-core --replicas=3
kubectl -n $NS rollout status deployment/$APP-core --timeout=240s
kubectl apply -f offloader/envoy-ingress.yaml
for n in 1 2 3; do kubectl -n $NS rollout status deployment/mec-envoy-gnb-$n --timeout=180s; done
```

The explicit `scale` is there because `kubectl apply` does not undo a replica
count that was changed live: after a `-local` method the Core pool is at 0, and
`apply` would leave it there.

If a Deployment was already running and you rebuilt its `:latest` image, `apply`
does not pull it again. Restart it (only then; a healthy Deployment does not need
it). These three Deployments use `strategy: Recreate`, so each one is down from
the moment the old Pod stops until the new Pod is ready (`0/1` in
`kubectl get deploy` meanwhile), and the image is pulled again on every start.
Wait for the rollouts before going on:

```bash
source "$MEC_REPO/deploy/final/env.sh"
kubectl -n placement rollout restart deployment/ue-telemetry deployment/placement-controller deployment/vertical-offloader
kubectl -n placement rollout status deployment/ue-telemetry --timeout=180s
kubectl -n placement rollout status deployment/placement-controller --timeout=180s
kubectl -n placement rollout status deployment/vertical-offloader --timeout=180s
```

If a rollout times out, nothing replaces the stopped Pod, so that component stays
down. Look at `kubectl -n placement get pods` and
`kubectl -n placement describe deployment <name>`; the usual causes are an image
tag missing from the registry, a missing `ue-telemetry-token` Secret, or (for
`ue-telemetry`) no node labelled `site=core`.

Give Prometheus about a minute to scrape before the first run: the adapter
metrics only appear once the `ue-telemetry` and `kubelet-cadvisor` jobs have
data. Then check:

```bash
source "$MEC_REPO/deploy/final/env.sh"
kubectl -n placement get deploy,svc
kubectl -n $NS get deploy | grep -E 'envoy|core'
kubectl get apiservice v1beta1.external.metrics.k8s.io
```

Expect `1/1` for `placement-prometheus`, `prometheus-adapter` and `ue-telemetry`
(and `placement-controller`, `vertical-offloader`, `mec-envoy-gnb-1/2/3` if you
applied them), `3/3` for `mec-placement-pedestrian-detection-core`, and the
APIService `True`.

### UEs

The UEs need a private inventory file. It is not in this repo, because it holds
the UE keys (`.private/` is git-ignored). The campaign reads it on the UE host
from the `inventory:` path in `experiments/campaign.yaml`.

The file has a single `subscribers` list. Each entry has exactly `gnb1`, `gnb2`
and `gnb3`, each with the path of a UERANSIM config (relative to the inventory)
and the IPv4 address that UE gets at that site:

```yaml
subscribers:
  - gnb1: {config: ue-001-gnb1.yaml, ip: <IPv4 of the UE at gNB-1>}
    gnb2: {config: ue-001-gnb2.yaml, ip: <IPv4 of the UE at gNB-2>}
    gnb3: {config: ue-001-gnb3.yaml, ip: <IPv4 of the UE at gNB-3>}
```

The three configs of a subscriber must share the same `supi` (`imsi-` followed by
15 digits), `key`, `op` (with `opType: OPC`), `amf` and slice SST, and each one
needs exactly one IPv4 session with its own `apn` (a different DNN per site) and
no `sd`. All addresses must be distinct.

Register the subscribers in Open5GS's MongoDB (it connects to
`mongodb://127.0.0.1:27017/`; set `OPEN5GS_MONGO_URI` to change that). Run it on a
machine that has the inventory; without `--inventory` it reads
`~/.config/5g-mec/ue-inventory.yaml`. The first command only checks and prints
the plan, the second inserts:

```bash
source "$MEC_REPO/deploy/final/env.sh"
source .venv/bin/activate
INVENTORY=~/.config/5g-mec/ue-inventory.yaml   # your private inventory
python -m utils.provision_ues --inventory "$INVENTORY" --verbose
python -m utils.provision_ues --inventory "$INVENTORY" --apply
```

Skip this if the UEs are already registered (for example on the testbed used for
the final runs). It refuses to insert an IMSI or address that already exists, so
the check above fails with `existing subscriber IMSIs or static addresses
conflict`; that means you are done with this step.

Then check the cluster and the UE host:

```bash
source "$MEC_REPO/deploy/final/env.sh"
bash experiments/run.sh check
```

## Running the experiments

There are three experiments, each with 7 phases of 120 s per method:

| Script | Experiment | Methods |
|---|---|---|
| `run-scaling-local.sh` | scaling with fixed placement (CPU HPA vs SLO-based HPA) | `baseline`, `proposed` |
| `run-vertical-mobility.sh` | placement with 9 fixed replicas (default scheduler vs mobility scheduler) | 4 (`baseline`/`proposed` x `-local`/`-vertical`) |
| `run-vertical-full.sh` | scaling and placement together | 4 (same as above) |

The placement and joint experiments run every method twice, without (RAN-only,
`-local`) and with vertical offloading (`-vertical`).

### How to run

Run everything from the repo root on the core node, after the Setup section
above (the `.venv`, the images, the platform, the UE registration, and
passwordless SSH and `sudo` to the UE host set in `experiments/campaign.yaml`).
The scripts and `run.sh` use `.venv` by themselves, so no `source` is needed
for them:

```bash
cd "$MEC_REPO"
bash experiments/run.sh check            # cluster and UE host must pass before a run
bash run-scaling-local.sh                # or run-vertical-mobility.sh / run-vertical-full.sh
```

The scripts take no other arguments. Each one picks the campaign settings
(a profile in `experiments/profiles.py`), names the run with a UTC timestamp
(for example `vertical_joint_full_20261201T120000Z`), and then does the
following for every method, one after another: clean up the previous method,
apply its manifests, set the `tc` delay, switch the offloader mode for the
vertical methods, start the UEs on the UE host, run the 7 phases, and collect
the data. `run-vertical-*.sh` also opens the offloader admin port-forward by
itself, so the offloader, the CN-MEC backend, and the Envoy ingress from the
Setup section must already be applied. Each method has 14 minutes of traffic
plus its own setup, so start the script in `tmux` or `screen`.

The log is written to `results/<campaign>.log` and the data to
`results/<campaign>/`. `run-vertical-*.sh` exits with the runner's non-zero
status if the campaign fails; check the log for the cause.

### Rendering the manifests only

Add `--plan-only DIR` to any script to render the manifests and the UE payloads
into `DIR` without touching the cluster (`DIR` must not exist yet):

```bash
cd "$MEC_REPO"
bash run-vertical-full.sh --plan-only /tmp/plan
```

The manifests in `deploy/final/` come from that output. This is the only step
that reads `autoscaler/autoscaler.yaml`: its values (SLO, CPU target, replica
bounds, scale-down damping) are written into the rendered HPA manifests. When
you apply `deploy/final/` by hand, that file is not used, so change it and
render again instead of editing the rendered manifests.

### Running a subset

The scripts always run all methods. To run only some of them, call the runner
directly with a profile from `experiments/profiles.py`:

```bash
cd "$MEC_REPO"
bash experiments/run.sh my_run --profile vertical-joint-local     # only the 2 RAN-only methods
bash experiments/run.sh my_run --profile vertical-joint-vertical  # only the 2 offloading methods
bash experiments/run.sh my_run --profile demo-proposed-vertical   # a single method
```

The `-local` and `-vertical` profiles exist for `vertical-joint` and
`vertical-mobility`, and `demo-<method>` exists for the joint experiment.
The vertical profiles need the offloader admin port-forward from "Applying a
method by hand" to be open, because only `run-vertical-*.sh` opens it for you.

## Applying a method by hand

`deploy/final/<experiment>/<method>/` has the same manifests the scripts apply,
numbered in apply order, plus `ue-payload.json` (the phase plan for the UE
host). The folder name says which scheduler and which HPA the method uses (see
`deploy/final/README.md` for the matching runner names). `-local` is
RAN-only, `-vertical` is with vertical offloading. Run one method at a time, and
finish its "After every method" block before starting the next.

Each block starts with `source "$MEC_REPO/deploy/final/env.sh"`. It defines these
helpers (`declare -f NAME` shows what one does):

| Helper | What it does |
|---|---|
| `arm_delete` | remove the previous method (HPAs, workload, Service, anchors) |
| `anchors_ready`, `routing_check` | wait for the edge anchors, show the Service routing and Pods |
| `offloader_local`, `offloader_vertical`, `offloader_status` | reset all sites to LOCAL, switch to vertical, show the routes |
| `core_pool N REGEX` | reset the offloader, scale the Core pool to `N`, wait until every site reports `core_ready_endpoints` matching `REGEX` |
| `managed_warn`, `seed_managed`, `wait_metric NAME` | joint only: check no managed Pods exist, scale the managed Deployment from 0 to 1, wait for an external metric |
| `ue_run <experiment>/<method>` | build the payload, run `campaign_ue check` and then `run` on the UE host (blocks for all 7 phases) |
| `ue_stop <method>`, `ue_collect` | abort the UE run, copy the UE results to `results/<campaign>-ue/` |

### Once per experiment

**Terminal 2** (keep open): the 5 ms inter-node delay used in every final run.
Ctrl-C removes it.

```bash
source "$MEC_REPO/deploy/final/env.sh"
source .venv/bin/activate
python deploy/final/tools/hold_tc_delay.py 5
```

**Mobility and joint only.** Each edge node is its own zone so
`trafficDistribution: PreferClose` keeps traffic on the same node (idempotent):

```bash
source "$MEC_REPO/deploy/final/env.sh"
kubectl label node gnb1 topology.kubernetes.io/zone=gnb1 --overwrite
kubectl label node gnb-2 topology.kubernetes.io/zone=gnb-2 --overwrite
kubectl label node gnb-3 topology.kubernetes.io/zone=gnb-3 --overwrite
kubectl get nodes -L topology.kubernetes.io/zone
```

**Mobility and joint only. Terminal 3** (keep open): the offloader admin port.

```bash
source "$MEC_REPO/deploy/final/env.sh"
kubectl -n placement port-forward --address 127.0.0.1 svc/vertical-offloader-admin 18086:8086
```

Then check the offloader (three sites, all `active_route: LOCAL`) and the Core
pool size. It is 3 on a freshly deployed platform and 0 if the last run ended on
a `-local` method; that is fine, because every `-local` and `-vertical` method
sets the pool itself with `core_pool`:

```bash
source "$MEC_REPO/deploy/final/env.sh"
curl -s $A/health; echo
offloader_status
kubectl -n $NS get deployment $APP-core -o jsonpath='{.spec.replicas}{"\n"}'
```

### Scaling

Schedule `3:1:1:1,9:3:3:3,15:5:5:5,21:7:7:7,24:8:8:8,12:4:4:4,3:1:1:1`. All Pods
run on `core-5g` with the default scheduler. No zones, offloader or anchors.
`ue_run` sends the traffic to the NodePort of the workload Service.

`scaling/cpu-hpa` (CPU HPA, 80%):

```bash
source "$MEC_REPO/deploy/final/env.sh"
arm_delete
kubectl apply -f deploy/final/scaling/cpu-hpa/01-adapter-configmap.yaml
kubectl -n placement rollout restart deployment/prometheus-adapter
kubectl -n placement rollout status deployment/prometheus-adapter --timeout=120s
kubectl apply -f deploy/final/scaling/cpu-hpa/02-workload.yaml
kubectl -n $NS rollout status deployment/$APP --timeout=240s
kubectl apply -f deploy/final/scaling/cpu-hpa/03-hpa.yaml
kubectl -n $NS get hpa
routing_check
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run scaling/cpu-hpa
```

`scaling/slo-hpa` (SLO-based HPA): the same, with `slo-hpa` in the paths.

```bash
source "$MEC_REPO/deploy/final/env.sh"
arm_delete
kubectl apply -f deploy/final/scaling/slo-hpa/01-adapter-configmap.yaml
kubectl -n placement rollout restart deployment/prometheus-adapter
kubectl -n placement rollout status deployment/prometheus-adapter --timeout=120s
kubectl apply -f deploy/final/scaling/slo-hpa/02-workload.yaml
kubectl -n $NS rollout status deployment/$APP --timeout=240s
kubectl apply -f deploy/final/scaling/slo-hpa/03-hpa.yaml
kubectl -n $NS get hpa
routing_check
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run scaling/slo-hpa
```

After every method:

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_collect
arm_delete
```

### Mobility

Schedule `24:1:11:12,24:1:17:6,24:1:22:1,24:1:16:7,24:1:11:12,24:1:6:17,24:1:1:22`.
No HPA. All four methods send their traffic through the Envoy ingress
(NodePorts 31801 to 31803), also the `-local` ones: they keep the offloader in
`local-only` and the Core pool at 0. The rendered `-local` payloads still hold a
`NODEPORT` placeholder, so `ue_run` takes the URLs from the `-vertical` payload
of the same method.

`mobility/default-scheduler-local` (default scheduler, no offload):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
arm_delete
kubectl apply -f deploy/final/mobility/default-scheduler-local/01-site-anchors.yaml
anchors_ready
kubectl apply -f deploy/final/mobility/default-scheduler-local/02-workload.yaml
kubectl -n $NS rollout status deployment/$APP --timeout=240s
routing_check
core_pool 0 '0'
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run mobility/default-scheduler-local
```

`mobility/mobility-scheduler-local` (mobility scheduler, no offload):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
arm_delete
kubectl apply -f deploy/final/mobility/mobility-scheduler-local/01-placement-configmap.yaml
kubectl -n placement rollout restart deployment/placement-controller
kubectl -n placement rollout status deployment/placement-controller --timeout=120s
kubectl apply -f deploy/final/mobility/mobility-scheduler-local/02-site-anchors.yaml
anchors_ready
kubectl apply -f deploy/final/mobility/mobility-scheduler-local/03-workload.yaml
kubectl -n $NS rollout status deployment/$APP --timeout=240s
routing_check
core_pool 0 '0'
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run mobility/mobility-scheduler-local
```

`mobility/default-scheduler-vertical` (default scheduler, offload). The block applies
`offloader/core-backend.yaml` first, so the Core pool exists (a no-op when it is
already there; `core_pool` then sets the replicas to 3). A managed Pod that
lands on `core-5g` counts as a Core endpoint, so 3 to 6 is accepted:

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
arm_delete
kubectl apply -f deploy/final/mobility/default-scheduler-vertical/01-site-anchors.yaml
anchors_ready
kubectl apply -f deploy/final/mobility/default-scheduler-vertical/02-workload.yaml
kubectl -n $NS rollout status deployment/$APP --timeout=240s
routing_check
kubectl apply -f offloader/core-backend.yaml
core_pool 3 '3|4|5|6'
```

Only if the output has no `TIMEOUT` and every site shows `active_route: LOCAL`
with `local_ready_endpoints >= 1`:

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_vertical
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run mobility/default-scheduler-vertical
```

`mobility/mobility-scheduler-vertical` (mobility scheduler, offload):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
arm_delete
kubectl apply -f deploy/final/mobility/mobility-scheduler-vertical/01-placement-configmap.yaml
kubectl -n placement rollout restart deployment/placement-controller
kubectl -n placement rollout status deployment/placement-controller --timeout=120s
kubectl apply -f deploy/final/mobility/mobility-scheduler-vertical/02-site-anchors.yaml
anchors_ready
kubectl apply -f deploy/final/mobility/mobility-scheduler-vertical/03-workload.yaml
kubectl -n $NS rollout status deployment/$APP --timeout=240s
routing_check
kubectl apply -f offloader/core-backend.yaml
core_pool 3 '3|4|5|6'
```

Only if the output has no `TIMEOUT` and every site shows `active_route: LOCAL`
with `local_ready_endpoints >= 1`:

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_vertical
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run mobility/mobility-scheduler-vertical
```

After every method:

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_collect
offloader_local
arm_delete
```

### Joint

Schedule `3:1:1:1,8:1:6:1,14:1:12:1,20:1:18:1,24:1:22:1,12:1:5:6,3:1:1:1`. The
managed Deployment starts at 0 replicas, and an HPA does not act at 0, so
`seed_managed` scales it to 1 after the Core pool check. The check has to come
first: a managed Pod on `core-5g` would count as a Core endpoint. The Core pool
must be exactly 0 (`-local`) or exactly 3 (`-vertical`) at that point. Traffic
goes through the Envoy ingress for all eight methods, as in mobility. The
`-vertical` methods apply `offloader/core-backend.yaml` first, so the Core pool
exists before `core_pool 3` sets it.

`joint/default-scheduler-cpu-hpa-local` (CPU HPA, default scheduler, no offload):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
arm_delete
kubectl apply -f deploy/final/joint/default-scheduler-cpu-hpa-local/01-adapter-configmap.yaml
kubectl -n placement rollout restart deployment/prometheus-adapter
kubectl -n placement rollout status deployment/prometheus-adapter --timeout=120s
kubectl apply -f deploy/final/joint/default-scheduler-cpu-hpa-local/02-site-anchors.yaml
anchors_ready
kubectl apply -f deploy/final/joint/default-scheduler-cpu-hpa-local/03-workload.yaml
wait_metric mec_baseline_cpu_dynamic_replicas_fixed3
kubectl apply -f deploy/final/joint/default-scheduler-cpu-hpa-local/04-hpa.yaml
kubectl -n $NS get hpa
routing_check
managed_warn
core_pool 0 '0'
seed_managed
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run joint/default-scheduler-cpu-hpa-local
```

`joint/default-scheduler-slo-hpa-local` (SLO HPA, default scheduler, no offload):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
arm_delete
kubectl apply -f deploy/final/joint/default-scheduler-slo-hpa-local/01-adapter-configmap.yaml
kubectl -n placement rollout restart deployment/prometheus-adapter
kubectl -n placement rollout status deployment/prometheus-adapter --timeout=120s
kubectl apply -f deploy/final/joint/default-scheduler-slo-hpa-local/02-site-anchors.yaml
anchors_ready
kubectl apply -f deploy/final/joint/default-scheduler-slo-hpa-local/03-workload.yaml
kubectl apply -f deploy/final/joint/default-scheduler-slo-hpa-local/04-hpa.yaml
kubectl -n $NS get hpa
routing_check
managed_warn
core_pool 0 '0'
seed_managed
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run joint/default-scheduler-slo-hpa-local
```

`joint/mobility-scheduler-cpu-hpa-local` (CPU HPA, mobility scheduler, no offload):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
arm_delete
kubectl apply -f deploy/final/joint/mobility-scheduler-cpu-hpa-local/01-placement-configmap.yaml
kubectl -n placement rollout restart deployment/placement-controller
kubectl -n placement rollout status deployment/placement-controller --timeout=120s
kubectl apply -f deploy/final/joint/mobility-scheduler-cpu-hpa-local/02-adapter-configmap.yaml
kubectl -n placement rollout restart deployment/prometheus-adapter
kubectl -n placement rollout status deployment/prometheus-adapter --timeout=120s
kubectl apply -f deploy/final/joint/mobility-scheduler-cpu-hpa-local/03-site-anchors.yaml
anchors_ready
kubectl apply -f deploy/final/joint/mobility-scheduler-cpu-hpa-local/04-workload.yaml
wait_metric mec_baseline_cpu_dynamic_replicas_fixed3
kubectl apply -f deploy/final/joint/mobility-scheduler-cpu-hpa-local/05-hpa.yaml
kubectl -n $NS get hpa
routing_check
managed_warn
core_pool 0 '0'
seed_managed
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run joint/mobility-scheduler-cpu-hpa-local
```

`joint/mobility-scheduler-slo-hpa-local` (SLO HPA, mobility scheduler, no offload):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
arm_delete
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-local/01-placement-configmap.yaml
kubectl -n placement rollout restart deployment/placement-controller
kubectl -n placement rollout status deployment/placement-controller --timeout=120s
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-local/02-adapter-configmap.yaml
kubectl -n placement rollout restart deployment/prometheus-adapter
kubectl -n placement rollout status deployment/prometheus-adapter --timeout=120s
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-local/03-site-anchors.yaml
anchors_ready
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-local/04-workload.yaml
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-local/05-hpa.yaml
kubectl -n $NS get hpa
routing_check
managed_warn
core_pool 0 '0'
seed_managed
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run joint/mobility-scheduler-slo-hpa-local
```

`joint/default-scheduler-cpu-hpa-vertical` (CPU HPA, default scheduler, offload):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
arm_delete
kubectl apply -f deploy/final/joint/default-scheduler-cpu-hpa-vertical/01-adapter-configmap.yaml
kubectl -n placement rollout restart deployment/prometheus-adapter
kubectl -n placement rollout status deployment/prometheus-adapter --timeout=120s
kubectl apply -f deploy/final/joint/default-scheduler-cpu-hpa-vertical/02-site-anchors.yaml
anchors_ready
kubectl apply -f deploy/final/joint/default-scheduler-cpu-hpa-vertical/03-workload.yaml
wait_metric mec_baseline_cpu_dynamic_replicas_fixed6
kubectl apply -f deploy/final/joint/default-scheduler-cpu-hpa-vertical/04-hpa.yaml
kubectl -n $NS get hpa
routing_check
managed_warn
kubectl apply -f offloader/core-backend.yaml
core_pool 3 '3'
```

Only if the output has no `TIMEOUT` (exactly 3 Core endpoints at every site):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_vertical
seed_managed
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run joint/default-scheduler-cpu-hpa-vertical
```

`joint/default-scheduler-slo-hpa-vertical` (SLO HPA, default scheduler, offload):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
arm_delete
kubectl apply -f deploy/final/joint/default-scheduler-slo-hpa-vertical/01-adapter-configmap.yaml
kubectl -n placement rollout restart deployment/prometheus-adapter
kubectl -n placement rollout status deployment/prometheus-adapter --timeout=120s
kubectl apply -f deploy/final/joint/default-scheduler-slo-hpa-vertical/02-site-anchors.yaml
anchors_ready
kubectl apply -f deploy/final/joint/default-scheduler-slo-hpa-vertical/03-workload.yaml
kubectl apply -f deploy/final/joint/default-scheduler-slo-hpa-vertical/04-hpa.yaml
kubectl -n $NS get hpa
routing_check
managed_warn
kubectl apply -f offloader/core-backend.yaml
core_pool 3 '3'
```

Only if the output has no `TIMEOUT` (exactly 3 Core endpoints at every site):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_vertical
seed_managed
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run joint/default-scheduler-slo-hpa-vertical
```

`joint/mobility-scheduler-cpu-hpa-vertical` (CPU HPA, mobility scheduler, offload):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
arm_delete
kubectl apply -f deploy/final/joint/mobility-scheduler-cpu-hpa-vertical/01-placement-configmap.yaml
kubectl -n placement rollout restart deployment/placement-controller
kubectl -n placement rollout status deployment/placement-controller --timeout=120s
kubectl apply -f deploy/final/joint/mobility-scheduler-cpu-hpa-vertical/02-adapter-configmap.yaml
kubectl -n placement rollout restart deployment/prometheus-adapter
kubectl -n placement rollout status deployment/prometheus-adapter --timeout=120s
kubectl apply -f deploy/final/joint/mobility-scheduler-cpu-hpa-vertical/03-site-anchors.yaml
anchors_ready
kubectl apply -f deploy/final/joint/mobility-scheduler-cpu-hpa-vertical/04-workload.yaml
wait_metric mec_baseline_cpu_dynamic_replicas_fixed6
kubectl apply -f deploy/final/joint/mobility-scheduler-cpu-hpa-vertical/05-hpa.yaml
kubectl -n $NS get hpa
routing_check
managed_warn
kubectl apply -f offloader/core-backend.yaml
core_pool 3 '3'
```

Only if the output has no `TIMEOUT` (exactly 3 Core endpoints at every site):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_vertical
seed_managed
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run joint/mobility-scheduler-cpu-hpa-vertical
```

`joint/mobility-scheduler-slo-hpa-vertical` (SLO HPA, mobility scheduler, offload):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
arm_delete
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-vertical/01-placement-configmap.yaml
kubectl -n placement rollout restart deployment/placement-controller
kubectl -n placement rollout status deployment/placement-controller --timeout=120s
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-vertical/02-adapter-configmap.yaml
kubectl -n placement rollout restart deployment/prometheus-adapter
kubectl -n placement rollout status deployment/prometheus-adapter --timeout=120s
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-vertical/03-site-anchors.yaml
anchors_ready
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-vertical/04-workload.yaml
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-vertical/05-hpa.yaml
kubectl -n $NS get hpa
routing_check
managed_warn
kubectl apply -f offloader/core-backend.yaml
core_pool 3 '3'
```

Only if the output has no `TIMEOUT` (exactly 3 Core endpoints at every site):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_vertical
seed_managed
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_run joint/mobility-scheduler-slo-hpa-vertical
```

After every method:

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_collect
offloader_local
arm_delete
```

### While the UE runs

Traffic starts when the UE log prints a line starting with `[RUN]`. In another
terminal, each block independent:

```bash
source "$MEC_REPO/deploy/final/env.sh"
kubectl -n $NS get pods -o wide -w
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
kubectl -n $NS get hpa -w          # scaling and joint
```

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_status                   # mobility and joint; repeat
```

The SLO HPA reads this metric, which shows up about 90 s after `[RUN]`:

```bash
source "$MEC_REPO/deploy/final/env.sh"
for i in $(seq 1 24); do kubectl get --raw /apis/external.metrics.k8s.io/v1beta1/namespaces/$NS/ue_p90_excess_latency_60ms_seconds | jq -e '.items[0].value' && break; sleep 5; done
```

Abort the UE run (use the method folder name, for example `cpu-hpa` or
`mobility-scheduler-slo-hpa-vertical`):

```bash
source "$MEC_REPO/deploy/final/env.sh"
ue_stop mobility-scheduler-slo-hpa-vertical
```

## Results

> The data in `results/` still comes from an earlier configuration (10 ms delay,
> L0 120 ms, weighted resource and traffic placement score). It does not match
> the code and manifests above and will be replaced.

`results/` holds one folder per experiment:
`scaling/`, `mobility/`, and `joint/`, one folder per method inside each.
The main files per method:

- `requests.jsonl.gz`: every request sent by the UEs (response time, status,
  which Pod and node served it). Unzip with `gunzip -k` before using the scripts.
- `pods-by-ramp.csv`: Pods per node at the end of each phase
- `hpa-status.jsonl`: HPA metric and replica target over time
- `summary.csv`, `summary-sites.csv`: p90 and SLO violations per phase and per gNB
- `*-hpa.yaml`, `*-workload.yaml`: manifests applied for that method

Plots are in `results/<experiment>/plots/`.

A by-hand run only produces the raw UE data in `results/<campaign>-ue/`. The
metric samplers, the telemetry check and the summaries come from the campaign
runner (`run-*.sh`).

## Teardown

Remove things in the reverse order of the Setup, so nothing is left pointing at
something that is already gone.

**After each method** (scripts do this themselves; by hand use the "After every
method" block above).

**After an experiment.** Offloader to LOCAL first, then put the Core pool back to
its original 3 replicas (mobility and joint):

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local
kubectl -n $NS scale deployment/$APP-core --replicas=3
kubectl -n $NS rollout status deployment/$APP-core --timeout=180s
kubectl -n $NS get deployment $APP-core
```

Stop the tc helper (Ctrl-C in terminal 2, which removes the delay) and the
port-forward (Ctrl-C in terminal 3). Check that the zones are unchanged:

```bash
source "$MEC_REPO/deploy/final/env.sh"
kubectl get nodes -L topology.kubernetes.io/zone
```

**Platform.** Prometheus keeps its history inside the Pod, so this drops it. The
`placement` and `services` namespaces and the `ue-telemetry-token` Secret stay.
Finish or clean up any running method first.

```bash
source "$MEC_REPO/deploy/final/env.sh"
offloader_local 2>/dev/null || true
kubectl delete -f offloader/envoy-ingress.yaml --ignore-not-found=true
kubectl delete -f offloader/core-backend.yaml --ignore-not-found=true
kubectl delete -f offloader/manifest.yaml --ignore-not-found=true
kubectl delete -f placement/deploy.yaml --ignore-not-found=true
kubectl delete -f collector/manifest.yaml --ignore-not-found=true
kubectl delete -f telemetry/05-prometheus-adapter.yaml --ignore-not-found=true
kubectl delete -f telemetry/03-prometheus.yaml --ignore-not-found=true
kubectl delete -f telemetry/01-node-exporter.yaml --ignore-not-found=true
```

To remove the namespaces as well (this also deletes Grafana if you deployed it
from `telemetry/04-grafana.yaml`):

```bash
source "$MEC_REPO/deploy/final/env.sh"
kubectl -n placement delete secret ue-telemetry-token --ignore-not-found=true
kubectl delete -f telemetry/00-namespace.yaml --ignore-not-found=true
```

**Python environments.** Leave any activated venv, and remove the ones you no
longer need (the UE host has its own `.venv` in `ue_project`):

```bash
deactivate 2>/dev/null || true
cd "$MEC_REPO" && rm -rf .venv .venv-export
```
