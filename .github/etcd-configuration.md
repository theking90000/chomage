# EtcdConfiguration

Proposed contract. The etcd package maintains one cluster-scoped definition
in [Resources](../packages/resources/README.md). The operator declares the
trust shared by the etcd members of one Talos [Cluster](cluster.md).

## Declaration

```yaml
apiVersion: etcd.chomage.dev/v1
kind: EtcdConfiguration
metadata:
  name: production
spec:
  ca: harbor-etcd-ca
```

`spec.ca` names a [Credential](credentials.md) containing the
[`certs.etcd` value from the Talos secrets bundle](https://github.com/siderolabs/talos/blob/v1.15.0/pkg/machinery/config/generate/secrets/bundle.go#L330-L340).
Its YAML fields `crt` and `key` hold the base64-encoded PEM certificate
and signing key. Keep this pair separate from the Talos and Kubernetes
authorities. Preserve it independently of the machines.

## From a reference to a member

An operator selects `production` in the
[`etcd` field of a control plane's TalosConfiguration](talos-configuration.md#proposed-configuration-references).
Several machines can use the same TalosConfiguration. Their enrollments
select different machines and WireGuard addresses.

1. The etcd configuration reader returns the declared CA reference from
   Resources. It needs no connection to a member.
2. `talos.Current` resolves the Credential, verifies the pair and renders
   `EtcdCAConfig` and [`EtcdMemberConfig`](https://docs.siderolabs.com/talos/v1.15/reference/configuration/etcd/etcdmemberconfig).
   Workers receive neither document.
3. [TalosEnrollment](talos-enrollment.md#proposed-cluster-reconciliation)
   selects the enrolled WireGuard address for advertisement and listening.
   It applies the machine configuration and verifies the local result.
4. Once per Cluster, the same reconciler compares the expected members
   with live etcd membership. It [bootstraps one member](talos-enrollment.md#etcd-bootstrap-and-health)
   when all declared members are verified empty and waiting to join.

Adding a member requires another enrollment. It leaves this declaration
unchanged. There is no member list, bootstrap target or progress flag here.
Removing a reference cannot authorize evicting a member, erasing etcd data
or replacing the CA. A missing CA blocks the affected configuration.
