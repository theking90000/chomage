# Metrics

Run one standalone Prometheus per cluster to query historical measurements
from annotated pods. Applications can announce endpoints before or after
installation. Discovery follows pod changes through the Kubernetes API.
[Metrics Server](metrics-server.md) independently supplies CPU and memory
measurements for autoscaling.

## Install and verify

```sh
chomage add metrics
```

For YAML, use the [official repository and chart digest](README.md#declare-a-package-in-yaml).

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: metrics
spec:
  repositoryRef: {name: official}
  chart: metrics
  digest: "sha256:<64 hexadecimal characters>"
```

After syncing, forward the internal Service to your workstation.

```sh
kubectl -n chomage-metrics port-forward svc/prometheus 9090:9090
```

Open [Targets](http://localhost:9090/targets) and query
`up{job="kubernetes-pods"}` in the Prometheus UI. A value of 1 means the
last scrape succeeded. For 0, inspect the target error and check the network
path, TLS certificate and response format. For missing targets, check the
live pod annotations, declared ports, namespace selection and discovery logs
with `kubectl -n chomage-metrics logs deploy/prometheus`.

The HTTP API at `http://prometheus.chomage-metrics.svc:9090` has no login.
Restrict network access to trusted clients. Anyone with access can read
collected metrics, target metadata and configuration.

## Publish a target

Put annotations on the pod template. This example shows the
[Portable Storage](portable-storage/README.md) controller's metrics port.

```yaml
spec:
  template:
    metadata:
      annotations:
        prometheus.io/scrape: "true"
        prometheus.io/port: "9808"
    spec:
      containers:
        - name: driver
          ports:
            - name: metrics
              containerPort: 9808
```

Prometheus scrapes running pods every 30 seconds. The annotation must match
a declared TCP port on a regular container. The port name is optional.
Use `prometheus.io/path` to override `/metrics` and `prometheus.io/scheme`
to select `https` instead of `http`. Certificates must be trusted and valid
for the pod IP. Scrapes send no Kubernetes credentials and do not follow
redirects. Remove the scrape annotation to stop collection.

## Scope and history

Configure these fields under `Package.spec.values`.

| Field | Default | Effect |
| --- | --- | --- |
| `namespaces` | `[]` | Watch all namespaces. Supply a list of existing trusted namespaces to scope both discovery and RBAC. |
| `retentionTime` | `15d` | Maximum age of stored blocks |
| `retentionSize` | `2GB` | Size threshold for deleting old blocks. Leave extra room for the write-ahead log and active data. |
| `existingClaim` | `""` | Use an existing writable filesystem PVC in `chomage-metrics` to keep history across pod replacements |
| `image` | Prometheus v3.17.0 by digest | Server image |

The service account can list and watch full pod objects in scope. Anyone
who can create pods there can publish metrics and consume monitoring
resources. Restrict the list on shared clusters.

By default, replacing the pod deletes its history, including on configuration
upgrades. For persistence, provision a dedicated [local volume](storage/README.md)
writable by UID/GID 65534. Set `existingClaim` before collecting data you want
to keep. Switching volumes does not migrate history.

Remove the Package and sync to stop collection. The namespace and any
independently managed claim remain. No application changes are required.
