# Scheduler core placement test

Functional test, not a performance comparison. Proposed scheduler, vertical configuration, 12 Pods, two phases of 180 s.

| Phase | UEs (gNB-1:2:3) | Dynamic Pods (core:gNB-1:gNB-2:gNB-3) |
|---|---|---|
| 1 | 10:1:1 | 1:4:0:1 |
| 2 | 4:4:4 | 0:2:2:2 |

Result: PASS. Main data: `stage4_core_awareness/`.
