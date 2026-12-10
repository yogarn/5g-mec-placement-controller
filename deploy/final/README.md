# Rendered manifests

What the campaign runner applied for every method, rendered with `--plan-only`.
Files are numbered in apply order and `ue-payload.json` is the phase plan for
the UE host. See [experiments/README.md](../../experiments/README.md) for the commands.

`-local` is RAN-only, `-vertical` is with vertical offloading. "Runner name" is
the name the campaign runner and the result folders use for the same method.

| Folder | Scheduler | Autoscaler | Runner name |
|---|---|---|---|
| `scaling/cpu-hpa` | default | CPU | `baseline` |
| `scaling/slo-hpa` | default | SLO | `proposed` |
| `mobility/default-scheduler-*` | default | none, 9 fixed replicas | `baseline-*` |
| `mobility/mobility-scheduler-*` | mobility | none, 9 fixed replicas | `proposed-*` |
| `joint/default-scheduler-cpu-hpa-*` | default | CPU | `baseline-*` |
| `joint/default-scheduler-slo-hpa-*` | default | SLO | `cross-slo-hpa-*` |
| `joint/mobility-scheduler-cpu-hpa-*` | mobility | CPU | `cross-cpu-hpa-*` |
| `joint/mobility-scheduler-slo-hpa-*` | mobility | SLO | `proposed-*` |

All Pods in `scaling/` run on core-5g.
