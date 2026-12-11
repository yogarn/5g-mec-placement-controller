# Functional testing

Checks that the testbed and each decision component behave as designed. These are not performance comparisons.

| Folder | Content |
|---|---|
| `01_network_delay/` | TCP round-trip time with and without the `tc` delay (`tc_ms` 0 and 5, columns `tcp_rtt_*`): 1.1 ms to 11.3 ms between nodes, below 0.5 ms within a node |
| `02_background_load/` | CPU and memory of each node before the runs (`kubectl top nodes`) |
| `03_telemetry_mapping/` | Share of request samples without a UPF node, per run (highest 0.034 %) |
| `04_hpa_scheduler_descheduler/` | SLO HPA scale-up and scale-down, scheduler placement and descheduler eviction. Copy of `03_scaling_and_placement/r1/proposed-local`, plus `controller-decisions.log` |
| `05_scheduler_core_placement/` | Scheduler places a Pod on the core node when the smallest gNB node is full, and withdraws it again |
| `06_descheduler/` | Descheduler evictions while UEs move between gNB sites |

`controller-decisions.log` keeps only the `scheduler bound` and `descheduler evicted` lines of the controller log, with the score of every candidate node.

## Where each number comes from

Times are UTC on 2026-12-10.

### HPA scale-up and scale-down (`04_hpa_scheduler_descheduler/`)

| Column | File | Field |
|---|---|---|
| Current and target replicas | `hpa-status.jsonl` | `current_replicas`, `desired_replicas` |
| p90 | `telemetry-prometheus.json` | `results.p90_seconds` (seconds) |
| Phase start times | `requests.jsonl.gz` | records with event `phase_start` |

Second 0 of the table is 372 s after the start of phase 1, the last HPA reading before the load surge of phase 4.

### Scheduler scores (`controller-decisions.log`)

Each `scheduler bound` line lists the chosen node and `scores=map[...]` with every candidate. A node missing from the map was not a candidate. The score is the share of requests of a node minus its share of dynamic replicas.

| Table rows | File | Lines |
|---|---|---|
| Requests concentrated on gNB-2 (UEs 1:18:1), Pods 1 to 4 | `04_hpa_scheduler_descheduler/controller-decisions.log` | 4 to 7 (08:13:34) |
| Requests on gNB-1 exceed what it can hold, Pods 1 to 3 (the third goes to core-5g) | `05_scheduler_core_placement/stage4_core_awareness/run/proposed-vertical/controller-decisions.log` | 8, 10, 12 (05:20:08, 05:20:39, 05:21:08) |

The node `gnb1` is called gnb-1 in the thesis.

### Descheduler evictions (`06_descheduler/`)

Copy of `02_placement_fixed_replicas/r1/edge_only/proposed-local` (9 Pods, UEs moving between gNB-2 and gNB-3).

| Column | File | Detail |
|---|---|---|
| Source and destination node, scores, difference | `controller-decisions.log` | `descheduler evicted` lines 11, 13, 15, 17, 19, 21 (phases 2 to 7; the first two evictions are the initial arrangement in phase 1) |
| Time until ready | `metrics.jsonl` | `ready_at` of the replacement Pod (the next `scheduler bound` line) minus the eviction time |
| UEs per phase | `run.json` | `schedule` |
