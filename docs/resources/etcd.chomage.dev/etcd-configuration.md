# EtcdConfiguration

EtcdConfiguration selects the certificate authority shared by the etcd members of one Talos cluster. A control plane references it through [TalosConfiguration.spec.etcd](../talos.chomage.dev/talos-configuration.md).

```yaml
apiVersion: etcd.chomage.dev/v1
kind: EtcdConfiguration
metadata:
  name: prod-store
spec:
  ca: prod-etcd
```

## spec

`etcd.chomage.dev/v1` · Cluster scope · `etcdconfigurations`

| Field | Type | Contract |
| --- | --- | --- |
| `ca` | string | Name of the [Credential](../credentials.chomage.dev/credential.md) containing the etcd CA certificate and signing key. Required · min length `1` · max length `253` |

## Membership

```text
TalosEnrollment/node01 -------+
                               +--> TalosConfiguration/control
TalosEnrollment/node02 -------+            |
                                            v
                               EtcdConfiguration/prod-store
                                            |
                                            v
                                   Credential/prod-etcd
```

All control planes running etcd in a cluster must reference the same EtcdConfiguration. The set of enrollments selecting etcd determines the expected membership. Declaring an EtcdConfiguration alone creates no members.

The etcd CA must be distinct from the Talos, Kubernetes and aggregation CAs.

[API definition](../../../packages/etcd/crds/etcdconfigurations.yaml)
