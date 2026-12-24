# Authorization in Chomage

**Redesign the decision once and migrate enforcement one owner at a time.**
[Issue #90][issue90] identifies authorization logic duplicated across
[controllers][owners]. Put the shared check in a pure Go package and reconcile grants
through Resources in the existing rounds. Each effect owner keeps its own credentials.
No component needs universal authority. Base, [native][native] and Compose keep their
execution models.

**Authority forms a forest independent of the execution tree.** An Application may ask a
DNS service to publish one endpoint. Writing the zone and appointing another writer each
require separate authority. Package metadata requests access under the same rules for
every publisher. Requests are inert until authorized.

## Check the complete transition

`Check(snapshot, authenticatedPrincipal, effect)` returns allow with proof IDs and
preconditions, deny with a reason, or unknown. The snapshot contains the protected
authorization revision and verified provider facts. Following
[Cedar’s request shape][cedar], scope a qualified, versioned action to its authority and
audience. Bind canonical typed attributes and the exact target incarnation, or an
approved parent and child slot for creation. **Deny by default.**
**Every effect needs one complete live chain and all mandatory guards.** A verified
prohibition overrides any grant.

Providers register fixed contracts within their domains. Trusted provider code derives
every effect from the caller, full old and new objects, resolved references and affected
targets. Include indirect changes to code, values, identities and destinations. Check
every effect of the [transition][transitions]. Applicants supply data only. Check API
access, service requests and delegation independently.

Show the reason and supporting proof for each planned difference. Report denied or
unsupported effects as `Blocked` and incomplete evidence as `Unknown`. Both prevent
execution. Across [Git sync][sync], bind an authenticated origin to the exact admitted
revision. Reject unsigned downstream effects unless explicitly preapproved for every
writer of that source. Never inherit the sync actor’s privileges. Before each write,
recheck live targets and grants and use [compare-and-swap][cas] against the observed
target revision.

## Anchor authority independently of clients

Pin the instance, trust epoch and authorized public keys independently of the editable
repository. [The CLI is a client][base]. Sign exact typed grant bytes with
[Ed25519][ed25519]. In an established cluster, keep one durable, protected, versioned
Kubernetes record per instance containing active signed grant digests and permanently
revoked IDs. A single authorization writer updates it by compare-and-swap. Exclude
ordinary sync. Grant IDs are never reused. Editable status conveys no authority.

**Live decisions require a fresh authenticated read.** Offline, accept only a current
signed snapshot supplied by a trusted operator. Ephemeral Resources project that
snapshot and cannot change durable authority. Without [freshness evidence][tuf], block
privileged decisions. After loss of the authority record, fence old authority before
reapproving under a new epoch.

## Reduce each grant to one live chain

Root policy anchors each chain. A grant binds its ID, parent revision, instance and
epoch, issuer, subject incarnation, one action, audience and resource scope, validity
interval, a use bit and an ordered list of delegation slots.

The use bit permits the holder to exercise the right. The first remaining slot permits
issuance and specifies the next recipient’s eligibility rule and maximum use bit. A
delegate-only holder can issue use when that slot permits it. Only the current subject
may issue. Consume one slot on that branch. The child may truncate the remaining suffix,
shorten validity and add conjunctive equality restrictions. It inherits every existing
restriction.

A policy can admit several eligible branches. Enforce exclusive assignments through a
conditional write to a single owner record. At issuance and use, verify every link,
issuer and recipient against current facts maintained by independently authorized
writers. Count control of a recipient’s code or identity as effective use. Reject
cycles, self-grants, stale revisions, cross-instance edges and combinations of partial
proofs.

**Example** — Root authorizes the access controller to issue, without exercising, `list`
on the `Machine` collection in one namespace. After verifying the Application UID,
release and runtime identity, it issues a use-only grant to that runtime. An independent
projector creates a [RoleBinding][projection] to a preapproved immutable Role. Give the
projector [bind authority][rbac] only for that Role. Fail-closed admission restricts the
binding to the verified runtime subject and active grant. Neither component needs
general `bind` or `escalate` authority.

Borrow chain reduction from [SPKI][spki], relationship checks from [OpenFGA][openfga]
and attenuation from [Biscuit][biscuit]. Implement these few rules directly in Go. An
offline token cannot prove that its grant remains active. Require current membership at
every link. V1 needs neither a general policy engine nor a new token format.

## Approve the Registry boundary once

Sign a [Registry policy][registry] covering a canonical repository path with segment
boundaries, permitted installation targets and exact scoped reads. Allow future verified
digests only for ordinary installs and those reads within the signed bounds.
**Installs and updates inside those bounds remain Git-only.** Activate only the verified
requested subset for the actual digest, release specification, live Application UID and
isolated runtime. Leave unrequested rights unissued. Block excess requests pending
explicit approval. Check who can replace the chart, values or identity and thereby
exercise the grant.

Reserve each public API group to an exact package and limit its publisher to definitions
in that group. Retain the reservation on withdrawal. Publishing a CRD grants no access.
A [shared field manager][definitions] cannot establish ownership. Require separate
approval of the artifact digest and exact specification for
[private upstream definitions][upstream]. Separate the Git reader, sync identity,
[Helm installer][flux] and runtime. Sync conveys no [editor publication][editor] or
pin-editing rights. Approve [direct client access][direct] independently.

## Enforce where the effect occurs

**Project only rights the target enforces exactly.** Use [scoped RBAC][rbac] for
representable reads with protected, never-reused ServiceAccount names. Ordinary RBAC
offers neither expiry nor instant revocation. Use it only where eventual withdrawal is
acceptable. [Fail-closed validating admission][admission] can check caller and old/new
objects on writes, including finalizer changes. It [cannot constrain reads][reads]. Put
strict dynamic checks behind a sole trusted mediator and close alternate access paths.
Otherwise block the effect.

Reserve [shared namespaces][workload] for mutually trusted workloads. Exclude privileged
charts. On `next`, the [shared privileged local API credential][local] and same-user
process tree form one trust boundary. They provide no independent isolation.

Authorize mediated [Key][key] use separately from reading ciphertext, decrypting or
disclosing plaintext. A mediator can authenticate a request without revealing the
credential. Delivery to a pinned recipient at a specific Key revision gives that
recipient possession. A signed approval supplies no secret. Keep the master identity
offline. Revoke or rotate exposed credentials at the provider. Fence unreachable holders
before replacement.

## Apply the decision to DNS

For [issue #77][issue77], the generic [credential consumer][consumer] on `main` has no
Kubernetes API token. It cannot run the proposed ExternalDNS integration unchanged.

Authorize each caller’s contribution separately. The [DNS writer][dns] combines
contributions into a private `DNSEndpoint`. Check allowed fields against protected, live
membership for every contributing parent UID. Reject arbitrary relabeling and allow the
writer to change only its own finalizer.

Give isolated ExternalDNS verified namespaced source reads, status writes and a
zone-scoped credential. Approve the release and version, consumer identity and
credential delivery separately. Preserve other contributors and refuse last-record
deletion on uncertain evidence, including an empty recovery snapshot. Keep publication
disabled until writer, source and ownership checks are enforceable.

## Test against server-setup

These design tests follow repository logic. They make no claims about a live
installation.

- [Matrix][matrix] may publish exact `/.well-known/matrix/client` and
  `/.well-known/matrix/server` responses on the website’s apex. Reject broader
  locations, arbitrary redirects and raw configuration. Authorize
  [wildcard certificate expansion][acme] separately. Withdrawal preserves the website.
- [Gitea][gitea] serves web traffic and metrics on one TCP port. [VPN tags][acl] expand
  to addresses. A port grant cannot protect `/metrics` from public access. Require HTTP
  enforcement.
- [Prometheus][prom] applies the first target’s authentication to the whole scrape job.
  Adding a destination requires fresh authority to send those credentials there.
- [Servarr][servarr] prepares backups by script. [Restic][restic] concatenates hooks.
  Permission to request a backup must never authorize arbitrary commands.

## Replace existing decisions incrementally

1. **Compare Registry reads.** Run the checker without writes. Explain every difference
   and verify parity for approved reads. Existing grants lack proof and cannot be
   promoted automatically. Obtain fresh approval where required.
2. **Switch one owner at a time.** Start with scoped reads, then access grants. Replace
   each duplicate decision without combining permissions. Test identity recreation,
   stale evidence and a second pass with zero writes. On rollback, block affected
   effects until the restored owner can enforce the same limits.
3. **Exercise one-shot approval.** Sign a live challenge bound to the exact change,
   target incarnation, executor, revision and expiry. Consume it atomically before
   dispatch. Restart invalidates outstanding challenges. After interruption, observe the
   outcome and reapprove remaining work. No transaction spans providers.
4. **Verify withdrawal and upgrade.** Complete external cleanup before normal
   revocation. In an emergency, revoke first and authorize cleanup separately.
   [Revoke descendants][grants] and reject reissuance from partial chains. Check
   independent paths and verify no unauthorized access remains. Keep the
   [release guard][guard] closed until stale bindings are gone. Report residual access
   until verified removed. Partial reads never prove withdrawal.

[issue90]: https://github.com/theking90000/chomage/issues/90
[owners]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/.github/OWNERSHIP.md
[native]: https://github.com/theking90000/chomage/blob/2a6c5f9bac0c1d695f34364aba0b21816cce82b8/runtimes/native/native.go#L60-L82
[cedar]: https://docs.cedarpolicy.com/auth/authorization.html
[transitions]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/applications/editor/authorization.go#L290-L387
[sync]: https://fluxcd.io/flux/components/kustomize/kustomizations/
[cas]: https://kubernetes.io/docs/reference/using-api/api-concepts/
[base]: https://github.com/theking90000/chomage/blob/2a6c5f9bac0c1d695f34364aba0b21816cce82b8/AGENT.md#L30-L81
[ed25519]: https://pkg.go.dev/crypto/ed25519
[tuf]: https://theupdateframework.github.io/specification/latest/
[projection]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/applications/core/api/runtime.go#L160-L169
[rbac]: https://kubernetes.io/docs/reference/access-authn-authz/rbac/
[spki]: https://www.rfc-editor.org/rfc/rfc2693#section-6.3
[openfga]: https://openfga.dev/docs/concepts
[biscuit]: https://doc.biscuitsec.org/getting-started/introduction
[registry]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/resources/core/registry.md#L26-L78
[definitions]: https://github.com/theking90000/chomage/blob/2a6c5f9bac0c1d695f34364aba0b21816cce82b8/packages/resources/definitions.go#L104-L142
[upstream]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/integrations/flux/delivery/upstream.md
[flux]: https://fluxcd.io/flux/components/helm/helmreleases/
[editor]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/resources/editor/permission.md
[direct]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/resources/core/kubernetes-access.md
[admission]: https://kubernetes.io/docs/reference/access-authn-authz/validating-admission-policy/
[reads]: https://kubernetes.io/docs/reference/access-authn-authz/admission-controllers/
[workload]: https://kubernetes.io/docs/concepts/security/rbac-good-practices/#workload-creation
[local]: https://github.com/theking90000/chomage/blob/2a6c5f9bac0c1d695f34364aba0b21816cce82b8/packages/resources/server/server.go#L68-L73
[key]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/docs/resources/core/key.md#L69-L90
[issue77]: https://github.com/theking90000/chomage/issues/77
[consumer]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/integrations/flux/delivery/credentials.md
[dns]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/.github/application-design/dns.md#L151-L205
[matrix]: https://github.com/theking90000/server-setup/blob/8d149910c753998e1e409aff115ee16ce3a8cc7a/nixos/modules/applications/synapse.nix#L322-L383
[acme]: https://github.com/theking90000/server-setup/blob/8d149910c753998e1e409aff115ee16ce3a8cc7a/nixos/lib/acme.nix#L112-L150
[gitea]: https://github.com/theking90000/server-setup/blob/8d149910c753998e1e409aff115ee16ce3a8cc7a/nixos/modules/applications/gitea.nix#L90-L166
[acl]: https://github.com/theking90000/server-setup/blob/8d149910c753998e1e409aff115ee16ce3a8cc7a/nixos/modules/security/acls.nix#L55-L83
[prom]: https://github.com/theking90000/server-setup/blob/8d149910c753998e1e409aff115ee16ce3a8cc7a/nixos/modules/monitoring/prometheus.nix#L14-L48
[servarr]: https://github.com/theking90000/server-setup/blob/8d149910c753998e1e409aff115ee16ce3a8cc7a/nixos/modules/applications/servarr.nix#L165-L229
[restic]: https://github.com/theking90000/server-setup/blob/8d149910c753998e1e409aff115ee16ce3a8cc7a/nixos/modules/backup/restic.nix#L128-L147
[grants]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/applications/core/access/grants.go#L257-L342
[guard]: https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/integrations/flux/resources/runtime.go#L15-L51
