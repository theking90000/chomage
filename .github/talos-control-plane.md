# TalosControlPlane

Proposed reconciler. For each declared Talos cluster with etcd enabled,
maintain one initialized etcd cluster and verify its members and health.
The [enrollments](talos-enrollment.md) already declare which machines
belong. TalosControlPlane owns no CRD, membership list or persisted
`bootstrapped` flag.

## What each reconciler owns

```text
TalosEnrollment "install-beacon"          TalosEnrollment "install-quay"
  | machine: beacon                         | machine: quay
  | member: beacon-backbone                 | member: quay-backbone
  +-------------------+---------------------+
                      v
          TalosConfiguration "beacon-os" (controlplane)
                      +-- cluster -----> Cluster "harbor"
                      +-- etcd --------> EtcdConfiguration "production"
                      +-- kubernetes --> KubernetesConfiguration "production"
```

[TalosEnrollment](talos-enrollment.md#proposed-control-plane-and-worker-updates)
is the sole writer of each machine configuration. TalosControlPlane
observes the installed machines and can issue the Talos `Bootstrap` RPC
to one of them. Talos itself [starts etcd and joins additional members](https://docs.siderolabs.com/talos/v1.15/learn-more/control-plane).
The reconciler never calls `ApplyConfiguration`, removes a member or
resets a machine.

The two reconcilers run as independent siblings in a Compose group.
Enrollment can configure a node while etcd is unavailable. The control
plane reconciler can verify an existing cluster on a fresh run without
replaying enrollment. Neither invokes the other or depends on its result.

## Find the members

List TalosEnrollment in Resources on every pass. A proposed public
`talosenrollment.Current(ctx, name)` reader resolves each declaration
to its machine, Cluster, role, configuration references and NetworkMembers.
It reads through
[TalosConfiguration](talos-configuration.md#proposed-configuration-references)
without rendering secrets or contacting the machine.

Group by the referenced Cluster. Select control planes with an
[EtcdConfiguration](etcd-configuration.md). Workers and standalone
machines cannot initialize etcd. Check that the selected members agree
on the etcd configuration and any [KubernetesConfiguration](kubernetes-configuration.md).
Conflicting claims or inconsistent references block the group. Never
split it into separate clusters to make the inputs agree.

Resolve each target and `accessFrom` using [Network](network.md). The
reconciler needs its own access to the source WireGuard key and Talos
client credentials. Use the [Talos client](talos.md) over the member's
private address on TCP 50000. Verify the installed identity, cluster,
role, effective configuration and advertised peer address before counting
the machine. No SSH, Kubernetes client or working Kubernetes API is
required to decide whether to bootstrap.

## Reconcile a group

Read [EtcdMembershipStatus](https://docs.siderolabs.com/talos/v1.15/troubleshooting/troubleshooting)
on every expected member. Compare the member list and etcd status from
the running members with the expected identities and peer addresses.
The [joining phase](https://github.com/siderolabs/talos/blob/v1.15.0/pkg/machinery/resources/etcd/membership_phase.go)
also occurs while a machine tries to join an existing cluster.

| Observation | Action |
|---|---|
| No selected members | Leave any existing machines and data alone. |
| A member or learner exists, or there is evidence of existing membership | Verify the existing cluster. Never bootstrap another member to repair a failed join or lost quorum. |
| Inventory, identity or membership is uncertain, a node is unreachable, or a request is still in flight | Report `Unknown` with the affected target. Do not initialize. |
| Configuration conflicts, denied access, or a member is leaving or has left | Report the blocker. Do not evict, reinitialize or infer withdrawal. |
| Every expected member is verified empty and waiting to join | Recheck the whole group and bootstrap one member as described below. |

For automatic initialization require a nonempty, complete group. Every
member must report `joining` with no member ID, outstanding error, existing
data or pending bootstrap. An absent service, an empty API response or an
unreachable Kubernetes endpoint cannot establish this condition.

Choose the lexicographically first Machine name in the full group.
Immediately before dispatch, recheck the declarations, routes, boot IDs
and membership evidence. A change invalidates the decision. Send one
[bootstrap request](https://github.com/siderolabs/talos/blob/v1.15.0/internal/pkg/etcd/requests.go#L40-L95)
to that member without an interactive prompt. Return `Pending` for a new
round, including after a lost reply. The request is asynchronous. Observe
the request and membership again before considering another write.
A timeout never selects a different machine.

## Verify the result

Check that the members report the same etcd cluster ID, the expected
voters and peer addresses, a leader and healthy quorum. Report and
preserve unexpected members. When Kubernetes is requested, also check
the [static pod status](https://github.com/siderolabs/talos/blob/v1.15.0/pkg/machinery/resources/k8s/static_pod_status.go)
of the API server, controller manager and scheduler through Talos.
A failing API server cannot justify a second bootstrap.

Return `Converged` without writing when the observations agree.
Report a known obstacle as `Blocked` and incomplete evidence as `Unknown`.
Waiting for a join or for evidence alone never drives a retry loop.

## Failure and recovery

For example, adding `quay` to an existing `beacon` cluster changes the
expected set. While `quay` reports `joining`, the existing member on
`beacon` rules out bootstrap. If `beacon` is unreachable, the missing
observation still rules it out. A later pass verifies both members.

If **all** members lose their data and satisfy the same empty condition
as a new installation, this policy creates a fresh, empty cluster.
It cannot recover Kubernetes objects. [Snapshot recovery](https://docs.siderolabs.com/talos/v1.15/build-and-extend-talos/cluster-operations-and-maintenance/disaster-recovery)
requires separate intent and must take precedence over empty initialization.

Deterministic selection does not serialize competing writers. The
distribution must provide a single active initializer per cluster.
A complete Resources list covers the published inventory at that instant.
It cannot prove that a [publisher](../packages/publish/publish.go) has
finished a multi-object change or that an omitted member has been retired.
How to establish completeness during concurrent publication remains open.
If the group cannot be established, report `Unknown` and preserve it.
