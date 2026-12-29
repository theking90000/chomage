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

## One server, from the outside in

The examples describe the same setup. They show how the pieces connect. Addresses, keys, cluster identifiers and images need your own values before use.

| I want to describe… | Resource |
| --- | --- |
| The server I have | [Machine](machine.md) |
| The address range for my private network | [Network](network.md) |
| One connection on that network | [NetworkMember](network-member.md) |
| A protected password, key or other value | [Credential](credential.md) |
| A key to unlock those values | [Identity](identity.md) |
| The group of servers that belong together | [Cluster](cluster.md) |
| Where the cluster gets its etcd signing key | [EtcdConfiguration](etcd-configuration.md) |
| The Kubernetes version, addresses and keys | [KubernetesConfiguration](kubernetes-configuration.md) |
| The role a server should play | [TalosConfiguration](talos-configuration.md) |
| Which server gets that role and network address | [TalosEnrollment](talos-enrollment.md) |
| The Chomage distribution that runs in Kubernetes | [Operator](operator.md) |

## Following a name

Start at [TalosEnrollment](talos-enrollment.md). Its `machine` field names the Machine, `configuration` names the TalosConfiguration and `network.member` names the NetworkMember. You can change a shared setting in one place. Check who uses it first.

The [distribution on your computer](../distributions.md) reads committed `.yaml` and `.yml` files throughout the repository. Keep one description per resource. You can put several in the same file with `---` between them. Check the spelling of `apiVersion` and `kind` carefully. Chomage can skip types it does not recognize.
