"""Strict configuration and read-only workload identification."""
from dataclasses import dataclass
from pathlib import Path
import math
import yaml


@dataclass(frozen=True)
class Settings:
    manifest: Path
    namespace: str | None
    prometheus_url: str
    latency_query: str
    slo_seconds: float
    min_replicas: int
    max_replicas: int
    interval_seconds: float
    mode: str
    mutate: bool
    eligible_nodes: tuple[str, ...]
    core_nodes: tuple[str, ...]
    cpu_utilization_query: str | None
    mobility_query: str | None
    mobility_age_query: str | None
    cpu_saturation: float
    q_min: float
    min_improvement: float
    telemetry_max_age_seconds: float
    cooldown_seconds: float
    max_metric_age_seconds: float
    scale_down_seconds: float
    deschedule_interval_seconds: float
    scheduler_name: str = 'mec-placement-scheduler'
    scheduler_interval_seconds: float = 1.0


def load_settings(path: str, *, allow_zero_min_replicas: bool = False) -> Settings:
    config_path = Path(path).resolve()
    with config_path.open() as f:
        data = yaml.safe_load(f)
    if not isinstance(data, dict):
        raise ValueError('configuration must be a mapping')
    allowed = {'manifest', 'namespace', 'prometheus_url', 'latency_query', 'slo_seconds',
               'min_replicas', 'max_replicas', 'interval_seconds', 'mode', 'mutate',
               'eligible_nodes', 'core_nodes', 'cpu_utilization_query', 'mobility_query',
               'mobility_age_query', 'cpu_saturation', 'q_min', 'min_improvement',
               'telemetry_max_age_seconds',
               'prefer_close', 'cooldown_seconds', 'max_metric_age_seconds',
               'scale_down_seconds', 'deschedule_interval_seconds',
               'scheduler_name', 'scheduler_interval_seconds'}
    if set(data) - allowed:
        raise ValueError(f'unknown configuration keys: {sorted(set(data) - allowed)}')
    for key in ('manifest', 'prometheus_url', 'latency_query', 'slo_seconds', 'min_replicas', 'max_replicas', 'mode'):
        if key not in data:
            raise ValueError(f'missing configuration: {key}')
    for key in ('manifest', 'prometheus_url', 'latency_query'):
        if not isinstance(data[key], str) or not data[key].strip():
            raise ValueError(f'{key} must be a nonempty string')
    mode = data['mode']
    if mode not in ('scaling-only', 'mobility-aware'):
        raise ValueError('mode must be scaling-only or mobility-aware')
    if type(data.get('mutate', False)) is not bool:
        raise ValueError('mutate must be a boolean')
    min_lower = 0 if allow_zero_min_replicas else 1
    if type(data['min_replicas']) is not int or data['min_replicas'] < min_lower:
        raise ValueError(f'min_replicas must be a {"nonnegative" if allow_zero_min_replicas else "positive"} integer')
    if type(data['max_replicas']) is not int or data['max_replicas'] < 1:
        raise ValueError('max_replicas must be a positive integer')
    if data['min_replicas'] > data['max_replicas']:
        raise ValueError('min_replicas exceeds max_replicas')
    nodes = data.get('eligible_nodes', [])
    if not isinstance(nodes, list) or any(not isinstance(n, str) or not n for n in nodes) or len(set(nodes)) != len(nodes):
        raise ValueError('eligible_nodes must be a list of unique node names')
    core_nodes = data.get('core_nodes', [])
    if (not isinstance(core_nodes, list) or
            any(not isinstance(n, str) or not n.strip() for n in core_nodes) or
            len(set(core_nodes)) != len(core_nodes)):
        raise ValueError('core_nodes must be a list of unique node names')
    if nodes and set(nodes).issubset(core_nodes):
        raise ValueError('at least one eligible node must be a non-core AN node')
    if mode == 'mobility-aware':
        if not nodes or any(not isinstance(data.get(k), str) or not data[k].strip() for k in ('cpu_utilization_query', 'mobility_query', 'mobility_age_query')):
            raise ValueError('mobility-aware mode requires eligible_nodes, cpu_utilization_query, mobility_query and mobility_age_query')

    def number(key, default, low, high=None, *, inclusive_low=False):
        value = data.get(key, default)
        if (isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value)
                or (value < low if inclusive_low else value <= low)
                or (high is not None and value > high)):
            raise ValueError(f'invalid {key}')
        return float(value)

    namespace = data.get('namespace')
    if namespace is not None and (not isinstance(namespace, str) or not namespace):
        raise ValueError('namespace must be a nonempty string')
    manifest = Path(data['manifest']).expanduser()
    if not manifest.is_absolute():
        manifest = config_path.parent / manifest
    scheduler_name = data.get('scheduler_name', 'mec-placement-scheduler')
    if not isinstance(scheduler_name, str) or not scheduler_name.strip():
        raise ValueError('scheduler_name must be a nonempty string')
    return Settings(manifest, namespace, data['prometheus_url'].rstrip('/'), data['latency_query'],
                    number('slo_seconds', None, 0), data['min_replicas'], data['max_replicas'],
                    number('interval_seconds', 15, 0), mode, data.get('mutate', False),
                    tuple(nodes), tuple(core_nodes),
                    data.get('cpu_utilization_query'), data.get('mobility_query'),
                    data.get('mobility_age_query'),
                    number('cpu_saturation', .8, 0, 1),
                    number('q_min', 1.0, 0, inclusive_low=True),
                    number('min_improvement', 0.05, 0, inclusive_low=True),
                    number('telemetry_max_age_seconds', 15.0, 0),
                    number('cooldown_seconds', 120, 0),
                    number('max_metric_age_seconds', 30, 0),
                    number('scale_down_seconds', 300, 0),
                    number('deschedule_interval_seconds', 30, 0),
                    scheduler_name.strip(), number('scheduler_interval_seconds', 1.0, 0))


def workload_identity(path: Path, namespace: str | None) -> tuple[str, str]:
    with path.open() as f:
        documents = list(yaml.safe_load_all(f))
    deployments = [d for d in documents if isinstance(d, dict) and d.get('apiVersion') == 'apps/v1' and d.get('kind') == 'Deployment']
    if len(deployments) != 1:
        raise ValueError('manifest must contain exactly one apps/v1 Deployment')
    metadata = deployments[0].get('metadata') or {}
    name, declared = metadata.get('name'), metadata.get('namespace')
    if not isinstance(name, str) or not name or (declared is not None and (not isinstance(declared, str) or not declared)):
        raise ValueError('Deployment requires metadata.name and a valid namespace')
    if namespace and declared and namespace != declared:
        raise ValueError('configured namespace conflicts with manifest')
    if not (namespace or declared):
        raise ValueError('namespace must be provided in the Deployment or configuration')
    return namespace or declared, name
