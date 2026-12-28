# Authorization

> **Scope.** Compare the [same decisions without these records](design/examples/infrastructure/policy.md).
> The proposal below explores one form of delegated authority.

**Design proposal.** Give someone a permission and decide whether they may use it, pass it
on, or both. Anyone allowed to delegate can make the same decision for others within the
limits they received.

Authorization is optional and can itself ship as a package. Its model has no concept of a
package, Registry or installation.

![How approvals, verified relationships and action owners work together](authorization/boundary.svg)

See [Kubernetes RBAC](kubernetes-rbac.md), [Credentials](credentials.md),
[Cryptography](cryptography.md) and the
[implementation guide](implementation/authorization.md).

## Three concepts

| Concept | Meaning |
|---|---|
| Capability | An action and its target. The owner defines both. |
| Relationship | A verified fact connecting a subject to an object. |
| Grant | A protected resource giving a subject authority over a capability. |

## Establish authority

Every chain starts with an independently authorized Grant. It identifies the subject, the
capability or approved family of capabilities, and whether the subject may use or delegate
it.

The authority can supply its decisions through protected, authenticated policy or sign
them for distribution. Signatures are optional. The chosen source must establish
authenticity and freshness. An unavailable source never authorizes accepting a weaker
alternative.

Protect current decisions against replay, including during recovery. If their freshness
cannot be established, privileged operations must stop.

## Delegate a permission

| `use` | `delegate` | What the holder can do |
|---|---|---|
| Yes | No | Exercise the capability. |
| No | Yes | Give others permission to exercise it or delegate it further. |
| Yes | Yes | Exercise the capability and pass it on. |

Delegation alone is powerful. Someone who can choose who receives access may be able to
direct a recipient they control to exercise it.

Each child names exactly one parent by its stable identity. Authenticate the issuer as the
parent’s holder and verify the parent permits delegation. Protect the accepted Grant
against unauthorized changes.

A child inherits the parent’s capability and restrictions. It may narrow the capability or
add requirements. It cannot remove inherited limits.

There is no need to predict future recipients, relationships or the number of delegation
steps.

## Keep requirements attached to the right subject

A requirement on a holder continues to apply to that holder throughout the chain. If a
team leader can delegate only while leading the team, every Grant issued under that
authority depends on their continued leadership.

A requirement on the recipient applies to whoever ultimately exercises the capability or
receives access in another system. If only team members may read a collection, every
delegation preserves that restriction.

An `issuer` requirement can restrict delegation to team leads at every step.

## Verify a relationship

```yaml
subject: inventory
relation: applications.example/fromRegistry
object: trusted-registry
```

The approval determines whose observations count for a particular relation and object. The
three fields alone cannot establish who observed the fact.

The verifier publishes a protected `Relationship` through Resources. Resources
authenticates the publisher and protects its identity, verified inputs and evidence
lifetime separately from the three fields.

The verifier rechecks the relationship when its inputs change. Confirmed absence rules out
a path that requires it. Missing or expired evidence leaves that path uncertain.

Permission to verify a relationship gives no right to exercise or delegate the resulting
capability. Permission to delegate a capability gives no right to appoint a trusted
verifier.

Reconcilers exchange observations through Resources. Authorization receives verified
evidence directly and executes no provider code.

## Include future operations

Any package can introduce actions and relationships within its own domain. Their owners
define their meaning. Other domains retain control over the effects they provide.

A standing approval can cover a family of operations. The trusted verifier can establish
that a new capability belongs to that family using the same relationship model.

```yaml
subject: {action: backup.example/snapshot, target: inventory-data}
relation: backup.example/belongsTo
object: approved-backups
```

A separate relationship can establish that the recipient owns the dataset.

A new verifier may supply evidence within independently approved limits. The trusted
verifier checks that evidence and remains responsible for confirming the relationship. An
operation’s name alone proves nothing.

## Example — Let Applications list Machines

An administrator chooses Access to allocate permission to list Machines. The administrator
requires every recipient to come from a trusted Registry.

The starting Grant `root-reads` gives Access permission to delegate
`resources.example/list` on `machines`. Access cannot perform the read.

![Access grants Inventory a read after Applications verifies its origin](authorization/relationship.svg)

Applications resolves Inventory’s exact release, verifies its origin against the approved
Registry and confirms the workload identity assigned to it. Applications publishes the
relationship shown above.

Access can now issue this Grant.

```yaml
apiVersion: authorization.chomage.dev/v1
kind: Grant
metadata:
  name: inventory-read
spec:
  parent: root-reads
  subject: inventory
  use: true
  delegate: false
```

Inventory inherits the capability and recipient requirement from its parent. It may list
Machines but cannot delegate that permission.

The example uses readable names. Reusing the name Inventory cannot transfer access. A new
release must qualify against its actual code and identity.

Access can issue another Grant to Capacity under the same approval. It can also authorize
another allocator to make further decisions within those limits. Neither requires another
administrator decision.

## Check the actual effect

```text
Check(recipient, capability, evidence) → Allowed, Blocked or Unknown
```

The checker performs no I/O. Each owner supplies current evidence and checks the actual
effects of a change, including indirect effects.

Follow each Grant to its starting authority. Verify the issuer and delegation permission
at every step, all inherited requirements and the final recipient’s permission to use the
capability. Reject cycles.

One complete live chain suffices. Separate chains cannot contribute pieces of a permission
that neither establishes independently.

Mandatory protections apply across all chains. A proven prohibition blocks the operation.
Missing evidence yields `Unknown` when it could change the decision. Both `Blocked` and
`Unknown` prevent execution.

Authenticate the recipient at use. Preparing access before the recipient starts requires a
protected, exclusive identity assignment and an authorized request for that exact
recipient and capability.

## Reconcile access

Compare authorized access with observed rights. Apply verified differences conditionally
and recheck after writes. Remove owned access only when every justification has failed or
a shared prerequisite has ended. Verify cleanup authority independently. Denying a request
or losing evidence never justifies removal on its own.

## Withdraw authority

Revoking a Grant invalidates every chain that depends on it. Revoking the starting Grant
invalidates all its descendants. An independent chain may still justify access.

External permissions can remain effective until removal completes. Verify their removal
independently. Immediate withdrawal requires a live check with no alternate access path.

Routine changes within an approval proceed unattended. The owner capable of destroying
irreplaceable data must establish recoverability or require approval for the exact
irreversible change. If recoverability is unknown, stop. Claim one-use approval atomically
before dispatch and verify uncertain outcomes before attempting another change.
