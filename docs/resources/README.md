# Resource API

A resource describes one part of your setup. The API is the set of names and fields Chomage understands. You can read the examples here without knowing a programming language.

## Reading an example

```yaml
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: cedar
spec: {}
```

This says “I have a machine called cedar.” The format is called YAML. Indentation shows which details belong together.

| Field | Meaning |
| --- | --- |
| `apiVersion` | Which set of definitions to use. Copy it from the example for that kind. |
| `kind` | What you are describing. |
| `metadata.name` | The name other resources use to refer to it. |
| `spec` | Your choices for this resource. Here `{}` means no extra settings. |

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

## Following a name

Start at [TalosEnrollment](talos.chomage.dev/talos-enrollment.md). Its `machine` field names the Machine, `configuration` names the TalosConfiguration and `network.member` names the NetworkMember. You can change a shared setting in one place. Check who uses it first.

The [distribution on your computer](../distributions.md) reads committed `.yaml` and `.yml` files throughout the repository. Keep one description per resource. You can put several in the same file with `---` between them. Check the spelling of `apiVersion` and `kind` carefully. Chomage can skip types it does not recognize.
