# What makes a cluster exist?

[Design](../../README.md) / [Infrastructure example](README.md) / [Machines](machines.md)

A machine running Talos, a reachable Kubernetes API and a member of the
intended cluster are three different observations. A deployment can
consume an existing cluster, maintain one, or use no cluster at all.

```text
  Existing service ------> Verify target and permitted operations ---+
                                                                    |
  Declared membership --> Host configuration --> Membership checks --+
                                                                    v
                                                      Usable target API
```

## Establish the external identity

Select the intended service through independently trusted evidence. Bind
its endpoint, served identity and durable membership to the selected
infrastructure. A familiar name or an answering API alone cannot prove
that a replacement is the intended target.

Before creating a new cluster, distinguish a new allocation from an
existing cluster that is temporarily unreachable. Discover authoritative
state independently of the failed endpoint. If that distinction is
unavailable, preserve the existing machines and report uncertainty.
A successful API connection also leaves the question of what the caller
may do there.

## One writer for a machine's effective configuration

The [standalone enrollment proposal](../../../talos-enrollment.md) explicitly
excludes cluster membership. If one owner requires a standalone host and
another requires that same host to run as a cluster member, the intents
conflict. Taking turns applying two full configurations will never converge.

For a new cluster, prefer an existing owner that can maintain the intended
node configuration as a whole. If composition is needed, one owner resolves
compatible inputs for the host, network and cluster role into a single
effective configuration. The role owner can publish requirements and
observe membership. It cannot independently overwrite the same fields.

A deliberate move from standalone use needs verified [ownership](ownership.md)
transfer. There is no requirement to install every cluster member as a
standalone machine first.

## Membership and availability

Consider `beacon` serving the control plane and `atlas` supplying workload
capacity. A healthy `atlas` says nothing about whether the control plane
can survive loss of `beacon`. State the failures this exact arrangement
can tolerate. Verify the service's own rules for joining, quorum, removing
members and restoring durable state before permitting a topology change.

A restart during formation requires fresh evidence of the cluster's
lineage, existing members and the actual outcome of any attempted
initialization. Withhold an operation that could create a second
independent authority for the same intended cluster.

**Open.** Select and demonstrate an owner for node configuration, the
evidence of a new allocation, and the interface that proves membership
and safe replacement. An existing verified target can support the
[application exercise](notes.md) independently of these decisions.
