# TalosConfiguration

TalosConfiguration defines a reusable Talos machine role within a [Cluster](../chomage.dev/cluster.md). Each [TalosEnrollment](talos-enrollment.md) selects one configuration and supplies the machine and network member.

## Control plane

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

## spec

| Field | Type | Contract |
| --- | --- | --- |
| `cluster` | `string` | Required. Cluster name. |
| `type` | `string` | Required. `controlplane` or `worker`. |
| `etcd` | `string` | [EtcdConfiguration](../etcd.chomage.dev/etcd-configuration.md) name. Required for Kubernetes control planes and forbidden on workers. |
| `kubernetes` | `string` | [KubernetesConfiguration](../kubernetes.chomage.dev/kubernetes-configuration.md) name. Selects Kubernetes components for this role. |

## Component selection

```text
control --+--> Cluster/grove <----------------- worker
          |                                       |
          +--> KubernetesConfiguration <----------+
          |
          +--> EtcdConfiguration
```

A control plane can select etcd independently of Kubernetes. Omitting both references declares a Talos-only role. Removing an existing component reference does not authorize removal of the installed component.

[API definition](../../../packages/talos/crds/talosconfigurations.yaml)
