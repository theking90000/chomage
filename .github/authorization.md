# Authorization

**Design proposal.** An action is allowed when a current approval covers it and the caller
satisfies the relationships that approval requires.

The owner of each relationship verifies it. The owner of each action enforces it.
Authorization checks whether their evidence satisfies the approval.

![A standing approval, verified relationship and authenticated request feed the same check. The action owner enforces the decision.](authorization/boundary.svg)

Authorization is optional and can itself ship as a package. Its model has no concept of a
package, registry or installation.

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

The trusted verifier’s observation must identify the actual recipient or capability
specified at that step. The final recipient must be the authenticated caller. The relation
and object must match the approval exactly. A shared name proves nothing.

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
Check(caller, capability, evidence) → Allowed, Blocked or Unknown
```

Each owner checks the actual effects of a change, including indirect effects. The evidence
must establish a current approval, an authenticated caller and every required relationship.
Mandatory protections always apply.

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

A standing approval can cover a family of operations. An approved verifier can establish
that a new operation belongs to that family using the same three fields.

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
    check current authority and eligibility
    if evidence is missing, record Unknown and skip
    if a request is denied, record Blocked
    if withdrawal is proven, verify independent cleanup authority
    compare authorized access with observed access
    apply only verified differences against the current revision
    record Pending after writes or for immediate work
return the highest priority result
    Pending > Blocked > Unknown > Converged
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

Routine changes within an approval proceed unattended. Irreversible destruction requires
approval bound to the exact change and consumed once before execution. If recoverability is
unknown, stop. The owner capable of destroying the data must enforce that protection.
