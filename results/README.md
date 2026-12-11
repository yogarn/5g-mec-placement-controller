# Experiment results (2026-12-09 to 2026-12-11)

Raw results of a thesis testbed on SLO-aware autoscaling and traffic-aware Pod placement in a 5G MEC Kubernetes cluster (one core node, three gNB nodes).

| Folder | Content | Status |
|---|---|---|
| `01_scaling_only/` | Autoscaling experiment with fixed placement (copy of the L0 = 60 ms runs in `00_preliminary/01_`) | valid |
| `02_placement_fixed_replicas/` | Placement experiment (repetitions `r1`, `r2`, ...) | valid |
| `03_scaling_and_placement/` | Combined experiment, eight arms per repetition (`r1`, `r2`, ...) | valid |
| `00_preliminary/01_latency_floor_sensitivity/` | Latency floor L0 sensitivity (9 runs); L0 = 60 ms selected | valid |
| `00_preliminary/02_mobility_gnb1_saturation/` | Mobility run whose first phase overloads the smallest node (gNB-1) | not used for conclusions |
| `00_preliminary/03_functional_testing/` | Functional tests: network delay, background load, telemetry mapping, HPA, scheduler and descheduler | valid |
| `00_preliminary/04_eviction_threshold_sensitivity/` | Descheduler eviction threshold 0.05 and 0.10 | valid |

Request logs are stored as `requests.jsonl.gz`. Method folders use the names of the experiment runner (`baseline`, `proposed`, `cross-*`); [deploy/final/README.md](../deploy/final/README.md) maps them to the manifest folders.

## Reading the numbers

Use `metrics.csv` (rebuild with `python3 compute_metrics.py`). It counts a failed request as 10 000 ms in p90 and as an SLO violation (failed or slower than 150 ms).

**Do not take p90 from `ramp-summary.csv`, `summary*.csv`, `vertical-4arm-phases.csv` or the generated plots: those compute p90 over successful requests only.** When most requests fail they show a low p90 (for example 78 ms in a phase where 90 % of the requests timed out). The SLO violation rate in `vertical-4arm-phases.csv` does include failures.

Resource files (`resource-by-ramp.csv`, `resources-prometheus.json`) are labelled with a 5 s scrape interval and 45 s rate window from the sampler; the monitoring system scraped cAdvisor every 15 s.

## Common settings

5 ms one-way link delay, SLO p90 <= 150 ms, 5 requests/s per UE, one image per request. L0 sensitivity and `01_scaling_only` used controller revision `1d1a246`; folders `00_preliminary/02_`, `00_preliminary/03_functional_testing/05_`, `02_` and `03_` used `d0a6d90` (cross arms in `03_` `r1` and all arms in `03_` `r2` and `r3`: `c1b1793`; `02_` `r2` and `r3` and the `r3` run of L0 = 60 ms: `c1b1793`).
