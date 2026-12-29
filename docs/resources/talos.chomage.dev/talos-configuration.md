# TalosConfiguration

A TalosConfiguration describes a role that one or more servers can share. Each server gets its own name and address through a [TalosEnrollment](talos-enrollment.md).

```text
           Cluster "grove"
             ^         ^
             |         |
          control    worker
             ^         ^
             |         |
           cedar      pine
```

## Control plane

This role manages the cluster and runs etcd. On a single server it can also run your services.

```yaml
apiVersion: talos.chomage.dev/v1
kind: TalosConfiguration
metadata:
  name: control
spec:
  cluster: grove
  type: controlplane
  etcd: grove-store
  kubernetes: grove-services
```

## Worker

A worker adds room for services. It relies on the control plane to manage the cluster.

```yaml
apiVersion: talos.chomage.dev/v1
kind: TalosConfiguration
metadata:
  name: worker
spec:
  cluster: grove
  type: worker
  kubernetes: grove-services
```

## Fields

| Field | What to supply |
| --- | --- |
| `cluster` | Name of the [Cluster](../chomage.dev/cluster.md) supplying the Talos identity. |
| `type` | `controlplane` or `worker`. |
| `etcd` | Name of an [EtcdConfiguration](../etcd.chomage.dev/etcd-configuration.md). Only a control plane can use it. Required for a Kubernetes control plane. |
| `kubernetes` | Name of a [KubernetesConfiguration](../kubernetes.chomage.dev/kubernetes-configuration.md). Omit it for a machine without Kubernetes. |

You can initially leave out both `etcd` and `kubernetes`. Removing these settings later does not uninstall an existing cluster.

[API definition](../../../packages/talos/crds/talosconfigurations.yaml)
