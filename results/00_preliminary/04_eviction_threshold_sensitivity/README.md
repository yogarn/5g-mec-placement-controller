# Eviction threshold sensitivity

Proposed scheduler and descheduler on the placement experiment (9 Pods, same UE movement) with two values of the minimum score improvement (delta) that the descheduler requires before it evicts a Pod. All other settings are identical. 0.05 is the value used in the experiments.

| Directory | Content |
|---|---|
| `delta_0.05/` | copy of the proposed arms in `02_placement_fixed_replicas/r1` |
| `delta_0.10/` | the same two arms with threshold 0.10 |
