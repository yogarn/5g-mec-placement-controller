# Placement with a fixed number of replicas

No autoscaler; 9 Pods in every arm; 24 UEs moving between gNB sites over seven phases of 120 s (gNB-1:gNB-2:gNB-3 = 1:11:12, 1:17:6, 1:22:1, 1:16:7, 1:11:12, 1:6:17, 1:1:22). Baseline: default scheduler. Proposed: traffic-aware scheduler and descheduler (eviction threshold 0.05). `edge_only` keeps Pods on the gNB nodes; `vertical` adds 3 static core Pods and request offloading.

| Directory | Content |
|---|---|
| `r1/edge_only/`, `r1/vertical/` | repetition 1, all four arms (`edge_only` and `vertical` are two separate runs of the same day) |
| `r2/edge_only/`, `r2/vertical/` | repetition 2, all four arms (each arm is a separate run) |
| `r3/edge_only/`, `r3/vertical/` | repetition 3, all four arms (each arm is a separate run) |

**Note on re-runs:** occasionally a simulated UE loses its radio link and the gNB rejects its reconnection, so all of its later requests time out while the other UEs on the same gNB stay normal. This is a fault of the load generator. `r2/vertical/baseline-vertical` and `r3/edge_only/proposed-local` were affected and have been replaced by clean re-runs of the same configuration.
