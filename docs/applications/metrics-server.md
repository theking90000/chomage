# Metrics Server

Metrics Server provides recent pod and node CPU and memory measurements for resource-based autoscaling. Samples live in memory. Use a separate monitoring system for historical data.

## Installation

```sh
chomage add metrics-server
```

Use the [official repository and chart digest](README.md#declare-a-package-in-yaml) for the YAML alternative.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: metrics-server
spec:
  repositoryRef: {name: official}
  chart: metrics-server
  digest: "sha256:<64 hexadecimal characters>"
```

Install once per cluster. Metrics Server needs [kubelet serving certificates](../resources/kubernetes.chomage.dev/kubernetes-configuration.md#kubelet-serving-certificates) and a functioning [FirewallPolicy](../resources/networking.chomage.dev/firewall-policy.md).

## Defaults and overrides

| Package value under `spec.values` | Default |
| --- | --- |
| `image` | Upstream Metrics Server v0.9.2 pinned by digest |
| `metricResolution` | 15s |

The chart schedules one replica on a control-plane node, tolerates the
control-plane NoSchedule taint and requests 100m CPU and 200Mi memory.
It always installs a FirewallPolicy for kubelet access on TCP 10250.

Use a duration such as `15s`, `30s` or `1m` for `metricResolution`. With
the upstream 10-second kubelet timeout, use at least 12 seconds for
whole-second intervals. For example, to collect samples every 30 seconds
set the following field on the Package.

```yaml
spec:
  values:
    metricResolution: 30s
```

The policy grants access to all nodes from control-plane IPs and
Metrics Server pod IPs. Flannel can masquerade other workloads behind
those same node IPs. Restrict access to the namespace and its labels.

Before removal, identify autoscalers that depend on these measurements. Keep the operator and target machines online during firewall cleanup.
