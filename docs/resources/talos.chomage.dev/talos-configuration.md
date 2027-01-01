# TalosConfiguration

TalosConfiguration defines a reusable Talos machine role within a [Cluster](../chomage.dev/cluster.md). Each [TalosEnrollment](talos-enrollment.md) selects one configuration and supplies the machine and network member.

## Control plane

```yaml
apiVersion: talos.chomage.dev/v1
kind: TalosConfiguration
metadata:
  name: control
spec:
  cluster: prod
  type: controlplane
  etcd: prod-store
  kubernetes: prod-services
```

## Worker

```yaml
apiVersion: talos.chomage.dev/v1
kind: TalosConfiguration
metadata:
  name: worker
spec:
  cluster: prod
  type: worker
  kubernetes: prod-services
```

## spec

`talos.chomage.dev/v1` · Cluster scope · `talosconfigurations`

| Field | Type | Contract |
| --- | --- | --- |
| `cluster` | string | Cluster name. Required · min length `1` · max length `253` |
| `type` | string | Role for enrolled machines. Required · `controlplane`, `worker` |
| `etcd` | string | [EtcdConfiguration](../etcd.chomage.dev/etcd-configuration.md) name. Required for Kubernetes control planes and forbidden on workers. Conditional · min length `1` · max length `253` |
| `kubernetes` | string | [KubernetesConfiguration](../kubernetes.chomage.dev/kubernetes-configuration.md) name. Selects Kubernetes components for this role. Optional · min length `1` · max length `253` |

## Component selection

```text
control --+--> Cluster/prod <----------------- worker
          |                                       |
          +--> KubernetesConfiguration <----------+
          |
          +--> EtcdConfiguration
```

A control plane can select etcd independently of Kubernetes. Omitting both references declares a Talos-only role. Removing an existing component reference does not authorize removal of the installed component.

[API definition](../../../packages/talos/crds/talosconfigurations.yaml)
