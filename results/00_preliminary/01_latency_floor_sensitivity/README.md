# Latency floor (L0) sensitivity

Staircase load, autoscaling only, fixed placement. Every run contains a `baseline/` arm (default scheduler, CPU-based HPA) and a `proposed/` arm (latency-based HPA). The baseline does not read L0, so its nine arms are repetitions of the same configuration. Internal target 120 ms (0.8 x SLO).

One directory per L0 value, one subdirectory per repetition.

| Directory | Repetitions |
|---|---|
| `L0_00ms/` | r1 |
| `L0_60ms/` | r1, r2, r3 (**selected value**; r1 is the reported autoscaling run) |
| `L0_80ms/` | r1, r2 |
| `L0_90ms/` | r1, r2 |
| `L0_96ms/` | r1 |
