# Chomage documentation

Chomage manages machines, WireGuard networks and Kubernetes applications from a private Git repository. Describe what you want in YAML, commit it, then run `chomage` to reconcile your infrastructure.

## Set up an instance

1. [Initialize a private instance](../infrastructure/bootstrap/scaffold/README.md) to create the encrypted credentials and register Git access.
2. Review the [first installation requirements](../infrastructure/bootstrap/installation/README.md) before choosing a machine. Installation can erase the selected disk.
3. Learn how to [recover on a replacement computer](recovery.md) with a trusted checkout and your master password.

## Read a declaration

Each document describes one [resource](resources/README.md). For example, this [Network](resources/network.md) defines a private address pool.

```yaml
apiVersion: chomage.dev/v1
kind: Network
metadata:
  name: home
spec:
  subnet: 10.42.0.0/24
```

A [NetworkMember](resources/network-member.md) connects a machine or an external peer to the network. A [ClusterMember](resources/cluster-member.md) separately assigns a machine a Kubernetes role.

## Work with an existing checkout

Run these checks from the instance directory.

```sh
chomage --validate
chomage recovery check
chomage --plan
```

The first two checks run offline. The plan reads live state without applying changes. If the observed state differs from what you expected, [diagnose convergence](operations/diagnose-convergence.md) or trace [how Git changes reach the cluster](gitops.md).
