# 5g-scaling-placement-controller

SLO-based scaling and user mobility-aware Pod placement for a Kubernetes cluster
in a 5G two-tier MEC deployment. This is the code of my undergraduate thesis.

- **SLO HPA**: a standard HorizontalPodAutoscaler that scales on the p90 response
  time reported by the UEs, instead of CPU utilization.
- **Mobility scheduler**: a scheduler and descheduler that place Pods on the node
  where the requests come from, and move them when the users move.

This page shows how to set up the platform: the two controllers, optional
vertical offloading to the core node, and the UEs that send traffic. To reproduce
the experiments in the thesis, see [experiments/README.md](experiments/README.md).

## How it works

![Components of the two-tier MEC testbed](docs/architecture.png)

UEs send requests through the 5G network to an application Pod and report the
response times to the UE Collector. The SLO HPA reads their p90 to decide how many
Pods run. The mobility scheduler and descheduler read where the requests come from
to decide which nodes run them. The formulas and parameters are in
[experiments/README.md](experiments/README.md#parameters).

## Requirements

- Kubernetes (tested on K3s with Calico) with one core node labelled `site=core`
  and one node per gNB.
- A 5G core and RAN that give each site its own UPF. I used
  [Open5GS-Testbed](https://github.com/rayhanegar/Open5GS-Testbed) with the
  changes in `open5gs/` and UERANSIM for the UEs.
- Docker and a registry the cluster can pull from.
- A UE host outside the cluster with UERANSIM `nr-ue` and `sudo`.

The manifests contain the node names, addresses and registry of my testbed
(`gnb1`, `gnb-2`, `gnb-3`, `core-5g`, `10.34.211.140:30500`). Change them to
yours, including the SMF, AMF and UPF addresses in `collector/manifest.yaml`.

All commands run from the repository root.

## 1. Build the images

The application image needs the ONNX model first; see "Images" in
[experiments/README.md](experiments/README.md#images). The
manifests pin that image by digest, so replace it with yours.

```bash
docker build -t localhost:30500/placement-controller:latest placement
```

```bash
docker build -f collector/Dockerfile -t localhost:30500/ue-telemetry-collector:latest .
```

```bash
docker build -f offloader/Dockerfile -t localhost:30500/vertical-offloader:latest .
```

```bash
docker push localhost:30500/placement-controller:latest
```

```bash
docker push localhost:30500/ue-telemetry-collector:latest
```

```bash
docker push localhost:30500/vertical-offloader:latest
```

## 2. Deploy monitoring and the UE Collector

The token file holds one line that UEs must send with their reports.

```bash
kubectl apply -f telemetry/00-namespace.yaml
kubectl create namespace services
kubectl -n placement create secret generic ue-telemetry-token --from-file=token=/path/to/token
```

```bash
kubectl apply -f telemetry/01-node-exporter.yaml
kubectl apply -f telemetry/03-prometheus.yaml
kubectl apply -f telemetry/05-prometheus-adapter.yaml
kubectl apply -f collector/manifest.yaml
```

## 3. Deploy the mobility scheduler

```bash
kubectl apply -f placement/deploy.yaml
kubectl -n placement rollout status deployment/placement-controller --timeout=180s
```

## 4. Deploy the application with both

`deploy/final/joint/mobility-scheduler-slo-hpa-local/` is the complete setup for
the example application (pedestrian detection). Each edge node is its own zone, so
`trafficDistribution: PreferClose` keeps requests on the node they arrive at:

```bash
kubectl label node gnb1 topology.kubernetes.io/zone=gnb1 --overwrite
kubectl label node gnb-2 topology.kubernetes.io/zone=gnb-2 --overwrite
kubectl label node gnb-3 topology.kubernetes.io/zone=gnb-3 --overwrite
```

Configure the scheduler and the metric:

```bash
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-local/01-placement-configmap.yaml
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-local/02-adapter-configmap.yaml
kubectl -n placement rollout restart deployment/placement-controller deployment/prometheus-adapter
```

Deploy one static Pod per edge node, then the managed Deployment and its HPA. An
HPA does not act on a Deployment with 0 replicas, so start it at 1:

```bash
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-local/03-site-anchors.yaml
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-local/04-workload.yaml
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-local/05-hpa.yaml
kubectl -n services scale deployment/mec-placement-pedestrian-detection --replicas=1
```

## 5. Vertical offloading (optional)

When an edge site is overloaded, the offloader sends part of its requests to Pods
on the core node. UEs then send to an Envoy ingress at their own site (NodePorts
31801, 31802 and 31803 for gNB-1, gNB-2 and gNB-3).

```bash
kubectl apply -f offloader/manifest.yaml
kubectl apply -f offloader/core-backend.yaml
kubectl apply -f offloader/envoy-ingress.yaml
```

Use the manifests in `deploy/final/joint/mobility-scheduler-slo-hpa-vertical/`
instead of the `-local` ones in step 4. They let the scheduler use the core node
and leave room for the 3 core Pods in the replica limit:

```bash
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-vertical/01-placement-configmap.yaml
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-vertical/02-adapter-configmap.yaml
kubectl -n placement rollout restart deployment/placement-controller deployment/prometheus-adapter
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-vertical/03-site-anchors.yaml
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-vertical/04-workload.yaml
kubectl apply -f deploy/final/joint/mobility-scheduler-slo-hpa-vertical/05-hpa.yaml
kubectl -n services scale deployment/mec-placement-pedestrian-detection-core --replicas=3
kubectl -n services scale deployment/mec-placement-pedestrian-detection --replicas=1
```

The offloader starts in `local-only` mode. Open its admin port in one terminal:

```bash
kubectl -n placement port-forward svc/vertical-offloader-admin 18086:8086
```

Then turn offloading on from another:

```bash
curl -X POST -H "Authorization: Bearer $(cat /path/to/token)" -H 'Content-Type: application/json' -d '{"mode":"vertical"}' http://127.0.0.1:18086/mode
```

```bash
curl -H "Authorization: Bearer $(cat /path/to/token)" http://127.0.0.1:18086/status
```

Send `{"mode":"local-only"}` to `/reset` to turn it off again.

## 6. Set up the UE host

Clone the repository there, create the Python environment, and copy the same token
file to it:

```bash
python3 -m venv .venv
.venv/bin/pip install -r requirements.txt
```

The UEs are listed in a private inventory, for example `.private/inventory.yaml`
(git-ignored, because the UE configs hold keys). Each subscriber has one UERANSIM
config and one IP address per gNB, so it can move between sites:

```yaml
subscribers:
  - gnb1: {config: ue-001-gnb1.yaml, ip: <IPv4 of the UE at gNB-1>}
    gnb2: {config: ue-001-gnb2.yaml, ip: <IPv4 of the UE at gNB-2>}
    gnb3: {config: ue-001-gnb3.yaml, ip: <IPv4 of the UE at gNB-3>}
```

Register them in Open5GS (without `--apply` it only checks):

```bash
.venv/bin/python -m utils.provision_ues --inventory .private/inventory.yaml --apply
```

The exact rules for the UE configs are under "UEs" in
[experiments/README.md](experiments/README.md#ues).

## 7. Send traffic from the UEs

Run this on the UE host. It starts the `nr-ue` processes itself, moves UEs between
gNBs according to the schedule, sends images to the application, and reports every
response time to the UE Collector.

The schedule is a list of phases, each `total:gnb1:gnb2:gnb3` UEs. This one starts
with 3 UEs spread evenly, then moves a hotspot to gNB-2 and on to gNB-3:

```bash
sudo .venv/bin/python -m utils.experiment --armed --compact-response-log \
  --ue-config .private/inventory.yaml \
  --nr-ue /path/to/ueransim/build/nr-ue \
  --site-urls '{"gnb-1":"http://GNB1_IP:PORT/detect","gnb-2":"http://GNB2_IP:PORT/detect","gnb-3":"http://GNB3_IP:PORT/detect"}' \
  --image apps/pedestrian-detection/images \
  --telemetry-url http://CORE_IP:31669/observations \
  --telemetry-token-file /path/to/token \
  --phase-schedule 3:1:1:1,12:1:10:1,12:1:1:10 \
  --phase-duration 120 --rps-per-ue 5 \
  --output-dir results/my-run
```

Each `*_IP` is the node of that gNB. `PORT` is 31801, 31802 and 31803 with the
offloader. Without it, it is the NodePort of the application Service, the same for
all three:

```bash
kubectl -n services get svc mec-placement-pedestrian-detection -o jsonpath='{.spec.ports[0].nodePort}'
```

## 8. Check that it works

While the traffic runs, the HPA shows the metric, Pods move towards the busy gNB,
and the controller logs each placement and eviction:

```bash
kubectl -n services get hpa -w
```

```bash
kubectl -n services get pods -o wide -w
```

```bash
kubectl -n placement logs deployment/placement-controller -f
```

## Using it with your own application

| What | Where |
|---|---|
| Use the mobility scheduler | set `schedulerName: mec-placement-scheduler` on the Pod template, with CPU and memory `requests` |
| Which Deployment it manages | `manifest.yaml` in the `placement-controller-config` ConfigMap |
| Edge and core nodes | `eligible_nodes`, `core_nodes` and the three Prometheus queries in the same ConfigMap |
| Scaling target | the HPA's `scaleTargetRef` and `maxReplicas` |
| SLO, L0 | the adapter rule subtracts L0 in seconds (`- 0.06`); the HPA target is `target - L0` (`60m` = 120 ms - 60 ms) |
| Response times | clients report them to the UE Collector's `/observations` endpoint, see `benchmark/telemetry.py` |

The two parts work independently: the SLO HPA also works with the default
scheduler, and the mobility scheduler also works with a CPU HPA or a fixed replica
count. Manifests for each combination are in [deploy/final/](deploy/final/).

## Layout

```
placement/       mobility scheduler and descheduler (Go)
autoscaler/      HPA policy defaults, read when manifests are rendered
collector/       UE Collector, receives response times from the UEs
telemetry/       Prometheus, Node Exporter, Grafana, Prometheus Adapter
deploy/final/    ready-to-apply manifests for every method
apps/            the example application
offloader/       vertical offloading to CN-MEC (Envoy + xDS)
benchmark/       request client that runs on the UE host
experiments/     experiment runner and its documentation
utils/           helpers used by the experiment runner
open5gs/         changes on top of the base Open5GS testbed
results/         experiment data
```
