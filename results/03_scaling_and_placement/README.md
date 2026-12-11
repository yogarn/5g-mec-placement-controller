# Scaling and placement together

Eight arms per repetition: scheduler (default or traffic-aware) x autoscaler (CPU-based or latency-based) x mode (edge-only or vertical offloading). Seven phases of 120 s with a hotspot growing on gNB-2 (UEs gNB-1:gNB-2:gNB-3 = 1:1:1, 1:6:1, 1:12:1, 1:18:1, 1:22:1, 1:5:6, 1:1:1). One directory per repetition (`r1/`, `r2/`, ...).

| Arm prefix | Scheduler | Autoscaler |
|---|---|---|
| `baseline-*` | default | CPU, 80 % of requests |
| `proposed-*` | traffic-aware, with descheduler (threshold 0.05) | latency (floor 60 ms, internal target 120 ms) |
| `cross-slo-hpa-*` | default | latency |
| `cross-cpu-hpa-*` | traffic-aware, with descheduler | CPU |

The `cross-*` arms were run after the four main arms on the same day, with controller revision `c1b1793` (adds the cross arms only; the main arms render identically). Each of them keeps its own `campaign.yaml`.

In `baseline-local` the CPU autoscaler does not scale during the hotspot: the Pod on gNB-2 is pinned at its 1-CPU limit while the other three Pods are nearly idle, so the average utilisation stays near 75 %, below the 80 % target. Most requests from gNB-2 then time out.

## Overall results per repetition

Whole run (seven phases), failed requests counted as 10 000 ms. `>10000` is a client timeout.

| Mode | Scheduler | Autoscaler | SLO violation r1 | r2 | r3 | p90 r1 (ms) | r2 (ms) | r3 (ms) |
|---|---|---|---|---|---|---|---|---|
| edge-only | default | CPU | 67.35 % | 66.87 % | 67.32 % | timeout | timeout | timeout |
| edge-only | default | latency | 5.34 % | 6.28 % | 6.15 % | 78.0 | 85.1 | 79.6 |
| edge-only | traffic-aware | CPU | 0.02 % | 0.01 % | 0.01 % | 75.5 | 74.7 | 72.9 |
| edge-only | traffic-aware | latency | 5.1 % | 6.8 % | 3.63 % | 76.9 | 77.7 | 78.5 |
| vertical | default | CPU | 7.9 % | 6.91 % | 6.82 % | 104.6 | 98.9 | 98.3 |
| vertical | default | latency | 4.74 % | 4.59 % | 4.54 % | 94.3 | 86.7 | 82.2 |
| vertical | traffic-aware | CPU | 13.94 % | 4.98 % | 5.03 % | 719.6 | 91.6 | 88.5 |
| vertical | traffic-aware | latency | 3.76 % | 2.86 % | 4.28 % | 78.0 | 78.0 | 78.6 |

All three repetitions used the same configuration. In `r2` and `r3` all eight arms ran from controller revision `c1b1793`, one arm at a time, so each arm directory carries its own `campaign.yaml`, plus `result.json` and the gNB process state before and after (`nr_gnb_before.json`, `nr_gnb_after.json`; unchanged in every arm).
