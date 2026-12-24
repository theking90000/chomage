# Authorization in Chomage

> Let isolated Applications from this Registry list Machines in `chomage-apps` on `cluster-a` when they need to. Include future Applications and releases.

**Design proposal for [#90][issue90].** The administrator approves the rule once. Chomage
maintains access for every request that continues to qualify. The administrator writes no
authorization objects in Git.

![Approvals, verified identities and package rules determine who may grant access and who may use it. The target enforces the decision.](authorization/boundary.svg)

## Approve once

A standing approval describes what is allowed, who may receive it and who can pass it on.
Each package defines the capabilities it provides.

An independently configured signer approves one installation’s rules and revision. The CLI
has no special privilege.

The approval can cover a particular operation or a family of future operations.
Installation, upgrades, replacement, credential renewal, repair and withdrawal proceed
unattended within those limits.

A new release needs fresh verification. It needs no further approval if it still qualifies.
If the requested access exceeds the approval, it stays blocked.

## Follow one permission

A **capability** describes an operation and its target. Resources defines `list` and what
constitutes a collection.

Inventory and Capacity are example Applications. The approval allows the
[Access controller][grants] to pass this permission to qualifying Applications. Access
cannot exercise it. Inventory can exercise it but cannot pass it further.

![Access can grant Inventory and Capacity permission to list Machines. Neither can edit them.](authorization/delegation.svg)

Before starting Inventory, its installer requests access for the workload. Access verifies
the selected code, configuration and assigned identity. The resulting **Grant** describes
what Inventory currently receives.

```yaml
parent: application-machine-reads
subject: inventory
capability:
  action: resources.chomage.dev/v1/list
  target:
    cluster: cluster-a
    resource: machines.chomage.dev
    namespace: chomage-apps
```

`parent` identifies the approval or preceding Grant. `subject` identifies the authenticated
recipient. The example uses readable names. Reusing the name Inventory cannot transfer
access.

This permits [listing][verbs] complete [Machine][machine] objects in that collection,
including future Machines, across served versions. It gives no permission to modify
Machines, watch them or read Secrets.

When Capacity requests the same read, Access checks it independently.

A route can have several steps. Each step specifies who qualifies next and whether that
recipient can exercise the permission. Nobody can skip a step, form a cycle or widen the
original limits.

The controller derives each Grant from current observations. An Application that never
requests it receives nothing. A saved copy can explain access. It cannot authorize a request
or serve as a credential.

## Check the actual effect

Resources can check each read live. When Inventory lists Machines, Resources checks the
caller, the requested collection and the entire route back to a trusted approval.

Every restriction along one route must hold for that same operation. Two incomplete routes
cannot establish a permission together. One complete route suffices when all mandatory
protections pass. An unrelated incomplete route cannot invalidate a valid proof.

`Check(caller, effect, evidence)` returns `Allowed` with supporting evidence, `Blocked` when
permission is denied or a mandatory check fails, and `Unknown` when required evidence is
missing. Only `Allowed` permits the operation.

Consider changing which code runs as Inventory. Whoever controls that code can exercise
Inventory’s permissions. Check the [whole change][transitions], including the previous and
proposed state, before accepting it.

[Git sync][sync] gives a declaration no additional authority. Verify its origin or restrict
it to effects already approved for every writer of that source.

## Reconcile access

Use the existing Resources API and reconciliation rounds. Issuers derive Grants from
ordinary package requests. Each effect owner checks the result before acting.

```text
observe approvals, requests, identities and existing access
derive the access justified by complete verified routes
compare it with what the target currently permits

for each verified difference:
    recheck authority, evidence and target revision
    apply only if Allowed

if a write occurred or immediate work remains, return Pending
if a request was denied, return Blocked
if required evidence is missing, return Unknown
return Converged
```

Continue independent work when one dependency is unavailable. Each owner independently
verifies withdrawal. An incomplete view never authorizes deletion. Use
[conditional writes][cas] and observe again after conflicts or interruptions. Stop on
cancellation and report operational errors separately.

A second pass over a converged target writes nothing.

## Withdraw at the source

![A live check denies access after revocation. A Kubernetes RoleBinding may still work until its removal has been verified.](authorization/revocation.svg)

Remove Inventory’s request and its Grant disappears. Restore the request and it can qualify
again. To exclude Inventory permanently, change the rule that determines eligibility.

Removing a standing approval invalidates every route that depends on it. Check whether
another independent approval still permits the operation.

Kubernetes can enforce this read through a [RoleBinding][binding]. A trusted writer may
create and delete bindings and [bind][permissions] only the protected Role. A
[validating webhook][admission] verifies the exact Role, recipient and current Grant on
creation. Never reuse account names. Keep independent authority to remove the binding after
Inventory loses access.

Kubernetes may continue allowing reads until the binding is removed. Keep the
[release guard][guard] closed until [obsolete access][references] is gone. If every
[read][reads] must reflect current eligibility immediately, require a mediator that checks
each request and prevent direct access.

Keep the latest accepted revision of the signed approvals in protected, durable installation
state and [update it conditionally][cas]. Reject older revisions. If recovery cannot
establish [freshness][tuf], block privileged reads and writes.

## Packages define their own permissions

Imagine a backup package published after the administrator approved backups of each
Application’s own data.

![An authorized caller requests a snapshot. Backup checks its own action and uses a separate right to write to the repository.](authorization/extension.svg)

Any package can introduce permissions within its own domain. A verified publisher receives
an exclusive action prefix automatically under its standing approval. A new backup package
can introduce `backup.example/v1/snapshot` within that prefix.

The source restricts reads to the caller’s dataset. The repository permits only new backups
at the approved destination. Existing backups cannot be read, overwritten or restored.

Any new operation satisfying those limits qualifies automatically. The package cannot
establish eligibility by naming its operation or declaring itself safe.

Each [owner][owners] defines its operations and checks access to the effects it provides.
The checker uses independently verified facts without executing package code. Authorization
needs no central catalog of permissions.

## Confirm irreversible loss

Removing a replaceable replica proceeds unattended. Destroying the sole recoverable copy
requires explicit confirmation. If recoverability is unknown, stop and establish it first.

Bind confirmation to the exact operation, target, revision, executor and expiry. Claim it
atomically before acting. If the outcome is uncertain, observe what happened before seeking
fresh confirmation.

This protection belongs wherever the data can actually be destroyed. A workload with
unrestricted access to the underlying storage could bypass a confirmation performed
elsewhere.

## Cases the design must handle

Keep [editor publication][editor], [direct client access][direct] and
[Flux installation][flux] independently authorized. Isolate recipients of private grants.
Reserve [shared namespaces][workload] for mutually trusted workloads.

| Case | Required outcome |
|---|---|
| [Registry][registry] | Match canonical repository paths at segment boundaries. Reserve an API group to its package even after withdrawal. Publishing a CRD or sharing a [field manager][definitions] conveys no authority. Keep separate digest and specification approval for [private upstream CRDs][upstream]. Check schema changes for [data loss][prune]. |
| [Key][key] | A mediator can use a credential without disclosing it. Delivery gives the recipient possession. A signed permission cannot decrypt anything. Renew automatically within scope and rotate exposed credentials at the provider. |
| [DNS][issue77] | Authorize contributions independently. Restrict the [DNS owner][dns] to verified parents, permitted fields and its own finalizer. Give isolated ExternalDNS separate source, status and zone rights. The [generic consumer][consumer] lacks Kubernetes API access. Keep publication disabled until routing, credentials and ownership checks are enforceable. |
| [Matrix discovery][matrixurl] | Permit the two exact [discovery responses][matrix] and independently authorize a safe replacement when their issuer disappears, preventing silent transfer to the [website fallback][www]. |
| [Prometheus scraping][prom] | The first target supplies authentication for the entire job. Removing or reordering targets can redirect credentials intended for [Reposilite][reposilite]. Recompute the complete set of recipients and reject unauthorized delivery before applying the change. |

## Introduce it incrementally

For [#90][issue90], consolidate scattered decisions in one pure Go checker. Borrow
[delegation chains][spki], [verified relationships][openfga] and [attenuation][biscuit].
Start by comparing Registry decisions without writes. Resolve differences, then replace one
owner’s decision at a time. Verify obsolete access has disappeared before enabling
conflicting rights. Remove each superseded decision without combining permissions.

On `next`, the [local credential][local] and [native process tree][native] share trust.
Independent authorization requires identities and credentials that callers cannot borrow
from one another.

[issue90]: https://github.com/theking90000/chomage/issues/90
[grants]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/applications/core/access/grants.go#L257-L342
[verbs]: https://kubernetes.io/docs/reference/access-authn-authz/authorization/#request-verbs-and-authorization
[machine]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/applications/core/crds/machines.yaml#L1-L31
[transitions]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/applications/editor/authorization.go#L290-L387
[sync]: https://fluxcd.io/flux/components/kustomize/kustomizations/
[cas]: https://kubernetes.io/docs/reference/using-api/api-concepts/
[binding]: https://kubernetes.io/docs/reference/kubernetes-api/rbac/role-binding-v1/
[permissions]: https://kubernetes.io/docs/reference/access-authn-authz/rbac/#privilege-escalation-prevention-and-bootstrapping
[admission]: https://kubernetes.io/docs/reference/access-authn-authz/extensible-admission-controllers/
[guard]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/integrations/flux/resources/runtime.go#L15-L51
[references]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/applications/core/access/grants.go#L115-L172
[reads]: https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/
[tuf]: https://theupdateframework.github.io/specification/latest/
[owners]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/.github/OWNERSHIP.md
[editor]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/resources/editor/permission.md
[direct]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/resources/core/kubernetes-access.md
[flux]: https://fluxcd.io/flux/components/helm/helmreleases/
[workload]: https://kubernetes.io/docs/concepts/security/rbac-good-practices/#workload-creation
[registry]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/resources/core/registry.md#L26-L78
[definitions]: https://github.com/theking90000/chomage/blob/2a6c5f9bac0c1d695f34364aba0b21816cce82b8/packages/resources/definitions.go#L104-L142
[upstream]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/integrations/flux/delivery/upstream.md
[prune]: https://kubernetes.io/docs/tasks/extend-kubernetes/custom-resources/custom-resource-definitions/#field-pruning
[key]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/resources/core/key.md#L69-L90
[issue77]: https://github.com/theking90000/chomage/issues/77
[dns]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/.github/application-design/dns.md#L151-L205
[consumer]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/integrations/flux/delivery/credentials.md
[matrixurl]: https://github.com/theking90000/server-setup/blob/8d149910c753998e1e409aff115ee16ce3a8cc7a/nixos/modules/applications/synapse.nix#L39-L60
[matrix]: https://github.com/theking90000/server-setup/blob/8d149910c753998e1e409aff115ee16ce3a8cc7a/nixos/modules/applications/synapse.nix#L322-L383
[www]: https://github.com/theking90000/server-setup/blob/8d149910c753998e1e409aff115ee16ce3a8cc7a/nixos/modules/applications/www.nix#L45-L68
[prom]: https://github.com/theking90000/server-setup/blob/8d149910c753998e1e409aff115ee16ce3a8cc7a/nixos/modules/monitoring/prometheus.nix#L14-L48
[reposilite]: https://github.com/theking90000/server-setup/blob/8d149910c753998e1e409aff115ee16ce3a8cc7a/nixos/modules/applications/reposilite.nix#L78-L89
[spki]: https://www.rfc-editor.org/rfc/rfc2693#section-6.3
[openfga]: https://openfga.dev/docs/concepts
[biscuit]: https://doc.biscuitsec.org/getting-started/introduction
[local]: https://github.com/theking90000/chomage/blob/2a6c5f9bac0c1d695f34364aba0b21816cce82b8/packages/resources/server/server.go#L68-L73
[native]: https://github.com/theking90000/chomage/blob/2a6c5f9bac0c1d695f34364aba0b21816cce82b8/runtimes/native/native.go#L60-L82
