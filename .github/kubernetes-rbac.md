# Kubernetes RBAC

> **Scope.** This proposal explores a privileged writer with independent enforcement.
> Compare [how to establish the desired rights](design/examples/infrastructure/access.md)
> and [when delegated authority is needed](design/examples/infrastructure/policy.md).
> The setup identity used below needs an
> [independently established assignment](design/examples/infrastructure/initial-access.md)
> wherever it runs.

**Design proposal.** A Registry approval can authorize Roles for future APIs without
`cluster-admin`, but an independent admission guard must keep the writer within that
approval.

A new package requests permission to list every `reports` object in `data`. Its Registry
was approved before the package or the `reports.example` API existed. The approval allows
packages from that Registry to list every object of their assigned APIs in `data`. Each
package must still request the access it needs.

Before the first process starts, an independent verifier can establish eligibility from a
protected workload assignment. It verifies the package’s source and API assignment. A
guard ensures that only the verified code for this release can run under the assigned
ServiceAccount. Kubernetes authenticates the running caller. In this example the account
is `inventory-reader` in `inventory`. Its name is never reused. The request fits the
approval and needs no further human decision.

The optional Kubernetes RBAC package maintains [Kubernetes RBAC][rbac] objects for
authorized grants. Bootstrap, ordinary operation and recovery all use the same reconciler
and the same comparison and verification rules.

## Running locally

A reconciler running on a workstation can target a real Kubernetes cluster. Each local
process uses its own credentials and needs the same grants as a process running in the
cluster.

The local in-memory Resources service currently uses one privileged credential and has no
native RBAC enforcement. Isolation there requires separate process identities and
equivalent enforcement. If either is missing, keep delegation disabled. Never fall back to
the shared credential.

## Decide what to grant

[Authorization](authorization.md) requires one complete approval path covering the
recipient, action and target. Registering an API requires separate authorization, so
`list` never permits CRD creation.

Independent reconcilers exchange requests, evidence and results exclusively through
Resources. A package cannot certify its own API assignment or choose another release’s
identity. Missing or stale evidence leaves the decision unknown and blocks new access.

![The writer proposes a precise right. The Kubernetes API checks the writer and asks a separate admission webhook before accepting the change.](diagrams/kubernetes-rbac.svg)

## Bound the writer

Trusted setup selects the namespaces where the writer may operate and reserves the
generated names. Independent owners establish the API, identities, trust, TLS and
[admission][admission] guard.

Bootstrap or recovery can authorize a temporary, isolated invocation of the RBAC
reconciler under a setup identity. A running reconciler never gains setup privileges.

The setup invocation reconciles explicit, protected RBAC declarations. It first
establishes and verifies the minimum read access needed to obtain evidence and run the
guard.

Before granting the ordinary writer any authority, setup verifies that the guard protects
every delegated write, including changes to the writer’s own Role and RoleBinding. Keep
delegation disabled unless the webhook can authenticate API servers through mutual TLS.

Only then may the setup invocation reconcile the ordinary writer’s Role and RoleBinding.
The ordinary writer cannot grant itself access.

Setup authority to write ends with the invocation. Every right that remains, including the
writer’s own access, needs independent, continuing authorization.

Within those namespaces the writer can get, list, create and delete Roles and
RoleBindings. It can [`escalate` and `bind` Roles][limits] there. This lets it create
rules for APIs that appear later without receiving direct access to their data. It has no
cluster-admin grant.

Native RBAC alone would let the writer grant itself powerful rights in those namespaces. A
fail-closed validating admission webhook under a separate protected identity checks every
proposed write by the writer. It independently derives the exact permitted objects from
authoritative Resources. It checks the namespace, object identity, rules, role reference
and subject, and requires proof of ownership and withdrawal for deletion. It rejects any
other effect.

The API rejects matching writes when the webhook is unreachable. A deleted or bypassed
webhook provides no protection. Protect the writer’s own Role and RoleBinding too.
Withdraw the writer’s authority and let outstanding writes finish before changing
coverage.

Protection also prevents other callers from altering reserved objects or binding the
generated Roles to additional recipients. The webhook cannot write RBAC. Neither identity
can change trust, evidence, account assignments, API definitions, webhook configuration or
the other’s authority. Neither component needs the recipient’s credentials.

## Generate one exact right

For this grant the reconciler generates a Role in `data` with a single rule.

```yaml
rules:
  - apiGroups: ["reports.example"]
    resources: ["reports"]
    verbs: ["list"]
```

It generates one RoleBinding in `data` referring to that Role and naming exactly one
subject.

```yaml
subjects:
  - kind: ServiceAccount
    namespace: inventory
    name: inventory-reader
```

The reconciler treats each generated Role as immutable. Kubernetes also fixes the
[`roleRef` of a RoleBinding][binding] at creation. The pair grants `list` across all
served versions of `reports` in `reports.example` in `data`. It grants neither `get` nor
`watch`. This package does not project filtered lists, even where Kubernetes supports an
exact-name selector. If an operation requires narrower conditions, a protected owner must
enforce them and the caller must have no direct way around that check.

Each distinct right for a release identity gets its own pair. The generated names identify
the recipient, the right and the verified generation of the release and API assignment.
Other recipients never share the Role. If several parents justify the same pair, it
remains until the last justification is withdrawn.

The reconciler reads both objects, checks for existing references, creates a missing Role
first and verifies it before creating the binding. A matching pair needs no write. An
unexpected owner or conflicting identity blocks reconciliation.

## Withdraw access

A withdrawn request, revoked approval or ended assignment can independently invalidate a
grant. Confirmed failure of a mandatory condition disqualifies a grant even if other
release facts are missing. Uncertainty alone never authorizes removal. Once current
evidence establishes that no parent still authorizes the pair, the reconciler deletes the
owned binding first. It verifies absence and checks that the Role is unreferenced before
deleting it. A fresh pass can finish either step after interruption.

Kubernetes references ServiceAccounts and APIs by name. Recreating an account or replacing
an API under the same name can give an old binding a new meaning. A transferred release
must receive a fresh account name. Prevent API reassignment until obsolete access has been
removed and verified. Generation-specific Role names alone cannot prevent that transfer.

An approval for a specific API stays bound to the original namespace and API assignment
even after the old pair is removed. A new assignment can qualify under an approval that
covers future APIs in that family.

Matching objects prove that the declared RBAC rules are in place. Effective access can lag
behind creation or removal. An independent check can confirm the outcome of a particular
request at that moment. It cannot establish future access or global denial. An existing
watch can keep receiving events until it closes, even after Kubernetes denies new
requests.

Existing RBAC grants have no expiry. If evidence becomes unavailable or admission or
reconciliation stops, existing access may persist indefinitely. Removing this binding also
leaves independent grants intact.

Restoring an old snapshot can restore access that was already withdrawn. Before serving
the restored state, isolate affected identities and workloads. Keep them isolated until
each right has been verified against current approvals or safely removed.

See the [implementation guide](implementation/kubernetes-rbac.md).

[rbac]: https://kubernetes.io/docs/reference/access-authn-authz/rbac/
[binding]: https://kubernetes.io/docs/reference/kubernetes-api/rbac/role-binding-v1/
[admission]: https://kubernetes.io/docs/reference/access-authn-authz/extensible-admission-controllers/
[limits]: https://kubernetes.io/docs/reference/access-authn-authz/rbac/#privilege-escalation-prevention-and-bootstrapping
