# Staged Scheduler Test Summary (`sched_test_20261210`)

Generated UTC: `2026-12-10T05:27:30Z`

## Stage Overview

| Stage | Status | Summary |
|---|---|---|
| `stage1_smoke` | **PASS** | all criteria met |
| `stage2_cold_start` | **PASS** | all criteria met |
| `stage3_mobility` | **FAIL** | proposed-local phase_01: p90=9653.0ms > 150ms; proposed-vertical phase_01: p90=151.1ms > 150ms |
| `stage3b_threshold` | not run | - |
| `stage4_core_awareness` | **PASS** | all criteria met |
| `stage5_telemetry_outage` | not run | - |

## Stage 1 — Smoke
- Status: **PASS**
- Image digest: `10.34.211.140:30500/placement-controller@sha256:18f135c39408bbbe3a13cc1448cc1a5e0df354dd65b24ff2b9be6953b670cb33`
- ConfigMap keys: `{'core_nodes': ['core-5g'], 'q_min': 1.0, 'min_improvement': 0.05, 'telemetry_max_age_seconds': 15, 'mobility_age_query': 'time() - timestamp(ue_request_upf_placement_window_attempts{job="ue-telemetry-placement",node=~"gnb1|gnb-2|gnb-3"})'}`
- `mobility_age_query` ages (s): `{'gnb1': 0.05200004577636719, 'gnb-2': 0.05200004577636719, 'gnb-3': 0.05200004577636719}` (max `15.0s`)
- Controller log errors: `0`

## Stage 2 — Cold Start Without Traffic
- Status: **PASS**
- Prometheus `sum(q)` = `0.0` (`{'core-5g': 0.0, 'gnb1': 0.0, 'gnb-2': 0.0, 'gnb-3': 0.0}`)
- Dynamic pods (core:gnb1:gnb2:gnb3) before 65s hold: `0:2:2:2`, after hold: `0:2:2:2`
- Evictions: `0`, Descheduler noops: `{'below-min-score-improvement': 2}`

## Stage 3 — Mobility Run (4 Arms, Fixed 9, New Schedule, tc=5 ms, SLO=150 ms)
- Status: **FAIL**

| Arm | Total p90 (ms) | Max Phase p90 (ms) | Total V (%) | Evictions | Reversals (90s) | Noops | Offloader NACK / ACK-TO |
|---|---:|---:|---:|---:|---:|---|---|
| `baseline-local` | 327.3 | 9504.6 | 16.93% | 0 | 0 | `{}` | 0 / 0 (3 ev) |
| `proposed-local` | 75.5 | 9653.0 | 4.88% | 7 | 0 | `{'below-min-score-improvement': 22}` | 0 / 0 (3 ev) |
| `baseline-vertical` | 10000.0 | 10000.0 | 32.55% | 0 | 0 | `{}` | 0 / 0 (366 ev) |
| `proposed-vertical` | 93.2 | 151.1 | 3.37% | 5 | 0 | `{'below-min-score-improvement': 24}` | 0 / 0 (158 ev) |

### Stage 3 Per-Phase Breakdown (p90 / V / Dynamic Pods `core:gnb1:gnb2:gnb3` / Evictions)

| Arm | Metric | p1 | p2 | p3 | p4 | p5 | p6 | p7 |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| `baseline-local` | p90 (ms) | 9504.6 | 76.1 | 236.8 | 75.9 | 75.3 | 76.0 | 502.5 |
| `baseline-local` | V (%) | 33.29% | 0.66% | 21.54% | 0.10% | 0.03% | 0.17% | 61.92% |
| `baseline-local` | Dyn pods | 0:2:2:2 | 0:2:2:2 | 0:2:2:2 | 0:2:2:2 | 0:2:2:2 | 0:2:2:2 | 0:2:2:2 |
| `baseline-local` | Evictions | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| `proposed-local` | p90 (ms) | 9653.0 | 65.1 | 53.3 | 62.9 | 62.9 | 62.0 | 54.2 |
| `proposed-local` | V (%) | 33.19% | 0.56% | 0.01% | 0.01% | 0.00% | 0.00% | 0.00% |
| `proposed-local` | Dyn pods | 0:2:2:2 | 0:0:4:2 | 0:0:5:1 | 0:0:4:2 | 0:0:3:3 | 0:0:2:4 | 0:0:1:5 |
| `proposed-local` | Evictions | 0 | 2 | 1 | 1 | 1 | 1 | 1 |
| `baseline-vertical` | p90 (ms) | 10000.0 | 10000.0 | 10000.0 | 10000.0 | 10000.0 | 2680.5 | 2443.0 |
| `baseline-vertical` | V (%) | 25.43% | 53.79% | 42.09% | 26.78% | 20.32% | 23.41% | 36.36% |
| `baseline-vertical` | Dyn pods | 2:0:0:1 | 2:0:0:1 | 2:0:0:1 | 2:0:0:1 | 2:0:0:1 | 2:0:0:1 | 2:0:0:1 |
| `baseline-vertical` | Evictions | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| `proposed-vertical` | p90 (ms) | 151.1 | 91.8 | 88.1 | 87.4 | 86.3 | 90.6 | 89.6 |
| `proposed-vertical` | V (%) | 10.04% | 5.26% | 1.72% | 0.25% | 0.20% | 5.31% | 0.76% |
| `proposed-vertical` | Dyn pods | 0:1:1:1 | 0:0:2:1 | 0:0:3:0 | 0:0:2:1 | 0:0:2:1 | 0:0:1:2 | 0:0:0:3 |
| `proposed-vertical` | Evictions | 0 | 1 | 1 | 1 | 0 | 1 | 1 |

## Stage 4 — Core Awareness (`proposed-vertical`, fixed 12, `12:10:1:1,12:4:4:4`)
- Status: **PASS**
- Phase 1 dynamic pods: `1:4:0:1` (expected `1:4:0:1`), p90=`257.2 ms`, evictions=`3`
- Phase 2 dynamic pods: `0:2:2:2` (expected `0:2:2:2`), p90=`87.8 ms`, evictions=`3`
- Reversals (90s): `0`

