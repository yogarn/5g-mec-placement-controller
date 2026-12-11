# Mobility run with gNB-1 saturation

Seven phases of 120 s, 24 UEs, 9 Pods, four arms (baseline or proposed placement, each with edge-only or vertical offloading). Phase 1 spreads the UEs evenly (8:8:8), which overloads gNB-1 (4 CPUs; the other nodes have 24). The run therefore failed its phase 1 latency criterion, mostly through timeouts on gNB-1. It is kept as evidence of the capacity limit of gNB-1.

Main data: `stage3_mobility/run/`. `stage1_smoke/` and `stage2_cold_start/` are the checks run before it.
