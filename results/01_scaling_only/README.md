# Scaling only

Autoscaling experiment with fixed placement: all Pods run on the core node and only the number of replicas changes. `baseline/` uses a CPU-based HPA and `proposed/` the latency-based HPA with L0 = 60 ms. Staircase load over seven phases of 120 s.

| Directory | Content |
|---|---|
| `r1/` | repetition 1 (the reported run) |
| `r2/` | repetition 2 |
| `r3/` | repetition 3 |

These are copies of the `L0_60ms/` runs in `../00_preliminary/01_latency_floor_sensitivity/`, because the same data serves both the autoscaling experiment and the L0 sensitivity test.
