# Chomage

**Chomage is a multi-agent system for operating infrastructure.** Each
agent independently reconciles what it owns. Agents interact through
explicit contracts. A composition of agents can itself act as one agent.

Start with a laptop and machines you already have. Declare the
infrastructure and applications you want. Delegate the work a little
at a time until you can turn the laptop off. If you lose the
infrastructure, you should be able to rebuild from declarations,
credentials and backups preserved independently of it.

## Reconcile what you own

Give each managed effect one owner. That agent compares what it observes
with what was requested, makes the smallest change it is authorized to
make, then checks the result.

```text
  Desired state ---> Compare <--------- Observe
                        |                  ^
                 authorized change         |
                        v                  |
                     Actual state ---------+
```

When the two match, the agent writes nothing. After an interruption,
it observes again before acting. If it cannot act safely, it explains
what is missing. The same loop handles first use and repair.

For example, [Machine](../machine.md) maintains the resource definition
that lets an operator declare a machine called `beacon`. If the definition
disappears, Machine restores it. If `beacon` goes offline, Machine has
nothing to repair. Its job ends at the definition.

## Make interactions explicit

Connect agents only where one needs something another supplies. Their
contract says what crosses the boundary, who maintains it and what
decision it informs.

Suppose we want `beacon` to boot Talos and remain reachable over
WireGuard. In the [enrollment](../talos-enrollment.md), the operator
selects the host, its network member and a [TalosConfiguration](../talos-configuration.md).
The configuration selects the [Cluster](../cluster.md) that names the management member.

```text
  TalosEnrollment "beacon"
      |
      +-- machine ------------> Machine "beacon"
      +-- configuration ------> TalosConfiguration "beacon-os"
      |                             +-- cluster --> Cluster "harbor"
      +-- network.member -----> NetworkMember "beacon-backbone"
                                            +-- accessFrom --> NetworkMember "laptop"

  NetworkMember.status
                 |
                 v
          network.Current ----> TalosEnrollment
                                      |
                            observes and corrects
                                      v
                              Talos on "beacon"
```

Enrollment combines the native configuration with settings specific to
the machine. It uses the [Network library](../network.md) to read two
published WireGuard views. It uses the `beacon-backbone`
view to configure the host and the `laptop` view to reach it. It passes
an open connection to the [Talos client](../talos.md).

Change the selected configuration and enrollment rechecks the
installation. Machine and Network need no knowledge of Talos. Change
only `Cluster.spec.accessFrom` and enrollment can use another authorized peer
without rewriting an already correct installation.

The [configuration references](../talos-configuration.md#configuration-references)
give TalosConfiguration two optional inputs,
[EtcdConfiguration](../etcd-configuration.md) and
[KubernetesConfiguration](../kubernetes-configuration.md).
`talos.Current` renders these inputs before any node boots.
The [enrollment proposal](../talos-enrollment.md#proposed-cluster-reconciliation)
covers binding those settings to the private network and deciding whether
to bootstrap etcd. Enrollment currently manages standalone machines.

## Compose recursively

A group of reconcilers has the [same contract](../../base/base.go) as
any one of its members. Its caller asks for a reconciliation pass and
receives a result.

In one possible arrangement, [Resources](../../packages/resources/README.md)
provides access to a shared API for a single child. That child is a
[group](../../packages/compose/compose.go).

```text
  Resources
      |
      +-- Group
           |-- Git                  publishes declarations
           |-- Machine              maintains its definition
           |-- Credentials          maintains its definition
           |-- Etcd                 maintains the EtcdConfiguration definition
           |-- Kubernetes           maintains the KubernetesConfiguration definition
           |-- Talos                maintains Cluster and TalosConfiguration definitions
           +-- Identity             supplies unlocked age identities
                +-- Group
                     |-- Network            publishes member views
                     +-- TalosEnrollment    maintains its definition and standalone hosts
```

The tree shows who runs whom. The references above show who needs what.
If Git runs before the Machine definition exists, it can publish `beacon`
on a later pass. Machine never needs to know Git exists.

[Git](../../distribution/chomage-k8s/main.go) returns before enrollment
runs in this distribution. [Group](../../packages/compose/compose.go)
also continues after a child fails. A failed publication can leave a
partial list of machines. A distribution enabling automatic bootstrap
must supply a complete inventory before initialization. Enrollment
reads Resources and has no dependency on Git.

Replace [Git](../git.md) with a publisher that reads a directory and the
other agents keep their contracts. A Chomage instance manages at most one
Kubernetes cluster. Machines, networks and credentials can exist before
that cluster does. Each resource has a kind and a name in its inventory.
Separate instances can reuse the same names in independent inventories.

Moving an agent to another computer grants it no authority. You can
turn the laptop off once the remaining agents have the inputs and
permissions they need to act and verify the results without it.

Keep each part small enough to understand in isolation. If an existing
tool already maintains the condition you need, compose it. Write
Chomage code only for the work that remains.
