# Resource API

A resource describes one part of your setup. The API is the set of names and fields Chomage understands. You can read the examples here without knowing a programming language.

## How resources fit together

An arrow points to a resource named by the one on its left. Start with an enrollment to see how a server gets its role and address.

```text
TalosEnrollment
  |
  +--> Machine
  |      +--> Credential
  |
  +--> NetworkMember
  |      +--> Network
  |      +--> Credential
  |
  +--> TalosConfiguration
         +--> Cluster
         +--> EtcdConfiguration
         +--> KubernetesConfiguration
```

Several machines can use the same configuration. Each has its own enrollment and network member.

## Reading an example

```yaml
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: cedar
spec:
  provisioning:
    ssh:
      address: 192.0.2.10
      user: root
      key: cedar-ssh
```

This example names a server `cedar` and tells Chomage how to reach it for installation. The format is called YAML. Indentation shows which settings belong together.

| Field | Meaning |
| --- | --- |
| `apiVersion` | Which set of definitions to use. Copy it from the example for that kind. |
| `kind` | What you are describing. |
| `metadata.name` | The name other resources use to refer to it. |
| `spec` | Settings for this resource. Here they describe the SSH connection. |

Every kind listed here applies across the whole inventory, the collection of resources for one setup. Leave out `metadata.namespace`. Names must be unique within a kind. A Machine and a NetworkMember can both be called `cedar`.

## Resources by API group

The part before `/v1` in `apiVersion` tells you which group a resource belongs to. For example, both Network and NetworkMember use `networking.chomage.dev/v1`.

The examples describe one setup. Replace the sample addresses, keys, cluster identifiers and images with your own values.

### chomage.dev

- [Machine](chomage.dev/machine.md) identifies a server you already have.
- [Cluster](chomage.dev/cluster.md) gives a group of servers a shared identity.

### credentials.chomage.dev

- [Credential](credentials.chomage.dev/credential.md) holds an encrypted password, key or other value.
- [Identity](credentials.chomage.dev/identity.md) holds a key that can unlock those values.

### etcd.chomage.dev

- [EtcdConfiguration](etcd.chomage.dev/etcd-configuration.md) selects the credential that etcd uses to sign certificates.

### kubernetes.chomage.dev

- [KubernetesConfiguration](kubernetes.chomage.dev/kubernetes-configuration.md) sets the Kubernetes version, address ranges and credentials.

### networking.chomage.dev

- [Network](networking.chomage.dev/network.md) sets the address range for your private network.
- [NetworkMember](networking.chomage.dev/network-member.md) gives one participant an address and a key on that network.

### operator.chomage.dev

- [Operator](operator.chomage.dev/operator.md) selects the Chomage distribution to run in Kubernetes.

### talos.chomage.dev

- [TalosConfiguration](talos.chomage.dev/talos-configuration.md) defines a role you can share across servers.
- [TalosEnrollment](talos.chomage.dev/talos-enrollment.md) assigns a role and a network member to a particular server.
