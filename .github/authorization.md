# Authorization

**Design proposal.** An action is allowed when a current approval covers it and the caller
satisfies the relationships that approval requires.

The owner of each relationship verifies it. The owner of each action enforces it.
Authorization checks whether their evidence satisfies the approval.

![A standing approval, verified relationship and authenticated request feed the same check. The action owner enforces the decision.](authorization/boundary.svg)

Authorization is optional and can itself ship as a package. Its model has no concept of a
package, registry or installation.

See [Kubernetes RBAC](kubernetes-rbac.md), [Credentials](credentials.md),
[Cryptography](cryptography.md) and the [implementation guide](implementation/authorization.md).

## What an approval covers

| Concept | Fields | Who supplies it |
|---|---|---|
| Capability | `action`, `target` | The owner defines the operation and its target. |
| Relationship | `subject`, `relation`, `object` | A trusted verifier observes the fact. |
| Grant | `parent`, `subject`, `capability` | Authorization derives it from current approvals and evidence. |

A **standing approval** determines which capabilities may be granted, which relationships
qualify a recipient and whose observations count for each relationship and object.

Start with current rules signed by an independently trusted authority. Protect the current
approval revision against replay, including during recovery, and block privileged actions
until its freshness is established. Permission to publish and read observations must exist
independently of the rights they establish.

## Verify a relationship

Any package can define actions and relationships within its own domain. The owner defines
what a relationship means and how to verify it.

Where Resources is available, reconcilers exchange verified observations only through
Resources. The verifier publishes a protected `Relationship`. The three fields describe the
observed fact. Resources authenticates the publisher and protects its identity, verified
inputs and evidence lifetime separately from those fields.

The verifier rechecks the relationship and renews its evidence, confirms absence or reports
uncertainty. Evidence expires or becomes invalid when its inputs change.

The action owner supplies current observations to `Check`. The checker performs no I/O and
executes no provider code.

The verifier must identify the actual recipient or capability at each step.
The relation and object must match the approval exactly. Preparing access before
the recipient starts requires a protected, exclusive identity assignment and an
authenticated, authorized request for that exact recipient and right.

Verifying a relationship gives the verifier no permission to exercise or pass on the
resulting capability.

## Pass a permission on

An approval can let a recipient exercise a capability, pass it on, or both. It determines
who qualifies at each successive step.

Exercising the permission requires explicit authority to use it. Every step requires current
eligibility and a matching request or authorized handoff. Every inherited restriction
continues to apply. A recipient cannot skip a step, introduce another step or create a
cycle.

One complete path must authorize the requested action on the requested target. Separate
paths cannot contribute pieces of a permission that neither grants independently.

## Check a request

The decision is a pure function.

```text
Check(recipient, capability, evidence) → Allowed, Blocked or Unknown
```

At use, authenticate the recipient. Preparing access establishes no proof of
identity. Each owner checks direct and indirect effects against current approvals,
verified relationships and mandatory protections.

| Result | Meaning |
|---|---|
| `Allowed` | A complete path authorizes the effect and all mandatory protections pass. |
| `Blocked` | The effect exceeds the approval or violates a protection. |
| `Unknown` | Required evidence is missing or too old to establish the answer. |

Both `Blocked` and `Unknown` prevent execution. An unrelated incomplete path cannot
invalidate a complete one.

## Example — Applications from a trusted Registry

> Let Applications from this Registry list Machines when they request access. Include future Applications and releases.

![Applications verifies Inventory’s origin, Authorization matches that evidence to the request, and Resources enforces the read.](authorization/relationship.svg)

Resources defines `resources.example/list` and owns the `machines` collection. Applications
defines `applications.example/fromRegistry`.

The administrator approves a rule called `inventory-reads`. It permits listing the
collection when Applications verifies that the caller comes from `trusted-registry`.

Inventory requests the read. Applications resolves the exact release artifact, verifies its
origin against the approved source and confirms the workload uses that artifact. It
publishes the following relationship through Resources.

```yaml
subject: inventory
relation: applications.example/fromRegistry
object: trusted-registry
```

The example uses readable names. The actual evidence identifies the verified workload and
release. Identical YAML published by Inventory or evidence covering a different release
cannot qualify.

Resources supplies the authenticated caller, requested capability and current evidence to
`Check`. The rule requires the caller’s `applications.example/fromRegistry` relationship
with `trusted-registry` under Applications’ protected identity. Authorization can now derive
the Grant.

```yaml
parent: inventory-reads
subject: inventory
capability:
  action: resources.example/list
  target: machines
```

`parent` identifies the approval or preceding Grant. Nobody has to write Grants. A saved
Grant can explain a decision but cannot serve as a credential.

Resources checks the authenticated caller against that decision before allowing the read.
Inventory may use the permission but cannot delegate it.

A new release must qualify independently. If another Application requests the same read and
qualifies, it receives access automatically. Neither change requires another administrator
decision.

The same mechanism can use team membership verified by a directory without introducing teams
into Authorization.

## Include future operations

A standing approval can cover future operations. A new verifier may supply
evidence within independently approved limits. The trusted verifier checks it
and remains responsible for confirming the relationship. Permission to pass
on a capability never includes permission to trust another verifier.

```yaml
subject: {action: backup.example/snapshot, target: inventory-data}
relation: backup.example/belongsTo
object: approved-backups
```

The backup relationship qualifies the snapshot operation. A separate verified relationship
must establish that the caller owns `inventory-data`. The verifier checks that the
repository permits only new backups at the approved destination. An action’s name or prefix
alone grants nothing.

## Reconcile access

When access must be maintained in another system, reconcile it like any other resource.

```text
observe requested and existing access
for each request or existing right:
    evaluate every path and mandatory check
    a proven failure defeats uncertainty within a path
    if the requested change is authorized:
        apply only verified differences against the observed revision
    else if requested, record Blocked or Unknown
    if all justifications fail or a shared prerequisite has ended:
        verify current ownership and independent cleanup authority
        remove only proven obsolete access
    record Pending after writes or for immediate work
return Pending > Blocked > Unknown > Converged
```

Stop on cancellation and report operational errors separately. Remove only owned access
proven obsolete. Verify convergence before reporting success. A converged pass writes
nothing.

## Withdraw at the source

Withdraw the request, approval or qualifying relationship at its source. When a step ceases
to qualify, its Grant and dependent Grants disappear. Another complete path may
independently preserve access.

Confirmed absence rules out that path. Missing evidence cannot justify a new grant or prove
that access should be deleted.

External permissions can remain effective until removal completes. Verify their removal
independently. Operations requiring immediate withdrawal must pass through a live check with
no alternate access path.

Routine changes within an approval proceed unattended. The owner capable of
destroying data must stop if recoverability is unknown. Before dispatching an
irreversible change, it must atomically claim approval for that exact change
so no other attempt can use it.
