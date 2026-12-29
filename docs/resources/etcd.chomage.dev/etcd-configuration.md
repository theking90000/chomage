# EtcdConfiguration

Kubernetes stores the state of the cluster in etcd. This resource tells the control planes which signing key to use so their etcd members can recognize one another.

```yaml
apiVersion: etcd.chomage.dev/v1
kind: EtcdConfiguration
metadata:
  name: grove-store
spec:
  ca: grove-etcd
```

| Field | What to supply |
| --- | --- |
| `ca` | Name of the [Credential](../credentials.chomage.dev/credential.md) containing the certificate and signing key used to issue etcd certificates. |

All etcd members of one cluster share this configuration. Each control plane selects it through its [TalosConfiguration](../talos.chomage.dev/talos-configuration.md).

```text
Control plane A --+
                  +--> EtcdConfiguration
Control plane B --+           |
                              v
                     Credential "grove-etcd"
```

Use a separate certificate authority for etcd. Workers do not participate in etcd.

[API definition](../../../packages/etcd/crds/etcdconfigurations.yaml)
