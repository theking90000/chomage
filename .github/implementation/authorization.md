# Implement Authorization

> **Scope.** This guide applies to the multi-record proposal. Compare
> [which decisions need a separate record](../design/examples/infrastructure/policy.md)
> before choosing that proposal for a new design.

Read the [design](../authorization.md). Start with a new workload requesting one read. The
root grant predates both the workload and the API. If the approved verifiers establish the
exact assignment and scope, the read can be prepared without asking the administrator
again. Two workloads from the same source must be unable to borrow each other’s
assignments.

## Deliverable

Build a small, optional Go package with a **pure decision function**. Supply a Resources
adapter for grants and observations. Isolate trust verification in the selected source
adapter. The checker has no client, clock, private key, callbacks or imports from a
domain. It never writes access, invokes another reconciler or dispatches the effect.

| Participant | Responsibility |
|---|---|
| Independently trusted authority | Decide the limits, select trustworthy sources, authorize and activate the root grants |
| Relationship owner | Verify a fact under its domain contract, publish it and maintain its validity |
| Action owner | Resolve the real effect and actors, collect trustworthy evidence, enforce the answer and verify the result |
| Authorization | Evaluate the same concrete permission along each permitted path |
| Projection owner, when needed | Reconcile only the rights an external system can enforce faithfully |

A domain can supply new actions, targets and relationships without a checker change. It
must still supply an owner that implements their meaning. An untrusted component declaring
a new action has created no permission to use an existing service.

The model uses [relationship tuples](https://openfga.dev/docs/concepts) and the
[delegation principle in SPKI](https://datatracker.ietf.org/doc/html/rfc2693#section-6.3)
that each delegation retains upstream restrictions. Follow one parent at a time.

### Boundary with Chomage

- Leave Base, Compose and the runtime unchanged. An effect owner calls the checker in
  process. There is no global authorization loop and no remote decision service to start
  before the first check.
- If Resources is selected, reconcile the shared definitions through its ordinary
  definition helper. Exchange observations between independent reconcilers only through
  Resources. A pure library call exchanges no domain state between processes.
- The trusted environment supplies the initial authority and the narrow ability to read
  and publish the necessary facts. Authorizing these initial reads from the facts they
  must retrieve is circular. Keep this access independent and protect it from recipients.
- An authenticated connection alone does not distinguish reconcilers using the same
  powerful credentials. If the host cannot isolate the participants, treat them as one
  trusted participant. Do not offer delegated enforcement across that boundary.

## One decision

```text
Check(recipient, capability, evidence) → decision
```

`recipient` is the principal whose right is being checked. `capability` is one exact
operation. `evidence` is an immutable view constructed by the enforcing owner. `decision`
contains a result, a safe reason and, on success, the qualifying path. The path explains
the decision. There is no reusable token.

1. For **live use**, authenticate the principal making the request. Bind the session and
   the normalized operation to it. An authenticated request supplies intent for that one
   use.
2. For **preparing external access**, verify an independently protected assignment
   reserving the identity exclusively to that recipient. Require an authorized publisher’s
   current request for the same recipient and capability under the same assignment. The
   writer preparing access needs its own authority. It is never the recipient by proxy.
3. For **use through another owner**, check the original caller’s operation and the acting
   owner’s necessary permissions separately. Bind them to the same resolved plan. A
   powerful deputy cannot turn a request to edit one field into permission to select
   arbitrary destinations, commands or credentials.

For an asynchronous request, a protected record of the authenticated creator, immutable
request and current session can establish that creator’s intent. A custodian opening
material has its own authenticated local operation. No second generic request is
necessary.

The owner selects the mode from the real operation. The evidence contains the live request
or **both** the protected assignment and its authorized request for projection. It also
contains a verified current approval set, the necessary relationships, current grants,
trusted time bounds and the mandatory checks for the real effect. Record the identities
and versions that justified the decision. The owner revalidates them at the enforcement
boundary. Never decode a requester-supplied `evidence` or `allowed` value into a trusted
input.

## Values and identity

| Value | Meaning |
|---|---|
| Scope | One durable trust domain. A trusted binding fixes the scope, authority source, current record and acceptable sources |
| Reference | An opaque identity inside that scope. A name is sufficient only where its owner makes reuse impossible |
| Capability | `{action, target}`. An owner-qualified action string and a nonempty flat map of exact string fields |
| Relationship | `{subject, relation, object}`. Each endpoint is either `{ref}` or `{capability}`, exclusively |
| Grant | A root or child conferring use, delegation or both within inherited limits |

Use the same canonical principal across all observations for one assignment. Bind mutable
names to verified incarnations in the target or in required grant conditions. A fixed
grant for a reusable name is invalid unless the reviewed effect deliberately covers every
incarnation that could match it. A new process, release, tenant or owner must not acquire
authority through reuse of an identifier. A verifier may establish that a replacement
qualifies under the same standing grant. The checker never infers that continuity from a
name.

A domain defines the exact target schema and resolves aliases before checking. Represent a
simple target such as `machines` as `{"ref":"machines"}` on the wire. The
[introductory examples](../authorization.md#example--let-applications-list-machines)
abbreviate references. Compare the action and the complete target map by exact key and
value equality. Field order is immaterial. Missing and extra fields change the capability.
There is no partial match, wildcard, prefix, path navigation, template or inferred verb
hierarchy.

Use a stable qualified identifier for each action and relation. The owner controls its
meaning. An incompatible broadening needs a new identity and independent qualification.
Bind schema, release, assignment and effect changes through the verifier’s inputs. No
component may redirect an old action to broader behavior by changing its definition.

## Root authority

The checker accepts a **verified current set of root grants**. The host chooses how to
establish it, independently of any grantee. Keep signing, authentication, persistence and
clocks outside `Check`. A policy document cannot choose which source or key is trusted to
validate it.

| Source selected at setup | What the adapter must establish |
|---|---|
| Protected policy | Read the authoritative record over an authenticated channel. Only the independently authorized publisher can set the exact root grants. Verify scope, identity, integrity, current revision and continuity of that protection |
| Signed publication | Verify the [typed signature](cryptography.md#signatures) under the independent pin and compare the result to the protected active revision. Distribution may pass through an untrusted intermediary |

The first option needs no document signatures or signing key. It trusts the service and
its authorized publisher for the content. The second can authenticate copied bytes without
trusting the distributor. Neither makes a stale copy current. Never fall back from one
source to another after a missing record, verification error or outage. Missing authority
is `Unknown`. An authenticated current empty set rules out every root.

With Resources, the [authority record](#one-protected-record-per-scope) carries a document
with these fields in order. A trusted local caller can supply the same verified values
directly.

| Field | Contract |
|---|---|
| `scope` | Independently selected trust domain |
| `issuer` | Protected authority identity. For signed publication use `dsse.SHA256KeyID` calculated from the pinned key, never the outer key hint |
| `revision` | Positive integer, first 1, advanced by one on each replacement |
| `grants` | Complete array of root grants. Each has a distinct immutable `id` followed by the grant fields below, without `parent` |

The adapter identifies this exact policy revision by the SHA-256 digest of the
authenticated canonical body bytes, encoded as 64 lower-case hexadecimal digits. Call this
the head. It binds one-use confirmations. A child references one **grant**, so an
unrelated policy edit does not force the entire delegation tree to be republished.

## Grant

The authority selects initial holders and limits. Each holder with delegation chooses its
own successors. Subsequent transfers require no prearranged path, recipient list,
delegation depth or new root signature.

A root entry has `id`. A child is an immutable namespaced `authorization.chomage.dev/v1`
`Grant` with `spec.parent`. These are mutually exclusive. Accept roots solely from the
current authority. The remaining fields have the same meaning on both.

| Field in order | Contract |
|---|---|
| `subject` | One exact principal receiving the grant |
| `use` | Required boolean. Permits that principal to exercise the effective capability |
| `delegate` | Required boolean. Permits issuing children with use, delegation or both within this grant |
| `capability` | Optional exact action and target. An omitted child value inherits the entire parent scope |
| `require` | Optional array of additional relationship requirements. All are conjunctive |
| `until` | Optional exclusive UTC deadline. No child can outlive an ancestor |

Reject two false flags. Delegation is a specific power to assign use and further
delegation. A delegate-only allocator can create a use-only child. A use-only holder
cannot issue any child. Reject repeated principals, including direct self-grants.
Delegators able to control an eligible recipient may effectively exercise its rights.
Where separation matters, require independently enforced recipient eligibility and
isolation, including control over credentials, code and assignments. A delegate-only flag
cannot enforce that separation alone.

### Inherit restrictions by intersection

Evaluate one exact operation C at a time. Every exact capability in the chain must equal
C. A root without an exact capability must limit C through at least one approved family
requirement. A child can pin one member or add conditions. Reject contradictory exact
pins. Never replace a parent predicate, reinterpret a target string as a pattern or
combine different parents to make one grant. A child’s own broad condition can only reduce
the intersection. No general predicate containment algorithm is needed.

Each requirement has `by`, `subject`, `relation` and `object`. The issuer may add
requirements using independently recognized sources. That permission never extends the
trust assigned to a source. Bind subjects as follows.

| Subject | Object | Meaning throughout the chain |
|---|---|---|
| `holder` | `{"ref":"X"}` or `{"term":"capability"}` | The subject of the grant introducing this condition must remain qualified relative to X or C |
| `issuer` | Same choices | Every principal passing on this grant or any descendant, checked separately on each transfer |
| `recipient` | Same choices | The principal actually using C or receiving the external right must qualify relative to X or C |
| `capability` | `{"ref":"X"}` | C must belong to the approved family X |

For example, require the allocator to remain a team leader with `holder` and require every
eventual reader to be on the roster with `recipient`. A new intermediary need not be a
reader to pass the grant along. It cannot grant use to an outsider. To restrict who may
**delegate**, add an `issuer` condition. Check it against every sender from that grant
down, both on issuance and on subsequent use. With no such restriction the holder chooses
the next intermediary. No one needs to specify their number or order.

The following root covers the [worked RBAC decision](kubernetes-rbac.md#worked-decision).
The trusted classifier checks the family, the release verifier checks the final recipient,
and the API owner connects that same recipient to C. Omitting that last join would permit
cross-assignment.

```json
{
  "id": "read-assigned-collections",
  "subject": "allocator",
  "use": false,
  "delegate": true,
  "require": [
    {
      "by": "release-verifier",
      "subject": "recipient",
      "relation": "applications.example/fromRegistry",
      "object": {"ref": "trusted-registry"}
    },
    {
      "by": "api-owner",
      "subject": "recipient",
      "relation": "apis.example/assigned",
      "object": {"term": "capability"}
    },
    {
      "by": "scope-verifier",
      "subject": "capability",
      "relation": "access.example/memberOf",
      "object": {"ref": "data-collection-reads"}
    }
  ]
}
```

An independently authorized allocator can reconcile a child from a new verified request. A
request is intent, never an issued grant. The API name, recipient and any additional
conditions can all be new.

```yaml
apiVersion: authorization.chomage.dev/v1
kind: Grant
metadata:
  name: reports-read
spec:
  parent: read-assigned-collections
  subject: p-7
  use: true
  delegate: false
  capability:
    action: resources.chomage.dev/v1/list
    target:
      cluster: primary
      namespace: data
      group: reports.example
      resource: reports
```

For the [fixed read](../authorization.md#example--let-applications-list-machines), Access
receives this root. Inventory’s child inherits the exact target and the recipient
requirement.

```json
{
  "id": "root-reads",
  "subject": "access",
  "use": false,
  "delegate": true,
  "capability": {"action":"resources.example/list","target":{"ref":"machines"}},
  "require": [
    {
      "by":"release-verifier",
      "subject":"recipient",
      "relation":"applications.example/fromRegistry",
      "object":{"ref":"trusted-registry"}
    }
  ]
}
```

## Publish evidence

Use namespaced `authorization.chomage.dev/v1` resources. Reconcilers exchange Grants,
Relationships and the current authority through Resources. No registration call or action
catalog is necessary.

### Relationship

The API owner in the read example publishes this observation. The illustrative revisions
and validity time would come from fresh observations.

```yaml
apiVersion: authorization.chomage.dev/v1
kind: Relationship
metadata:
  name: assignment-observation
  namespace: api-owner-evidence
spec:
  subject: {ref: p-7}
  relation: apis.example/assigned
  object:
    capability:
      action: resources.chomage.dev/v1/list
      target:
        cluster: primary
        namespace: data
        group: reports.example
        resource: reports
status:
  state: Present
  inputs:
    assignment-7: "31"
    api-9: "41"
    ceiling-2: "5"
  validUntil: "2030-01-01T10:00:00Z"
```

Keep the triple immutable and the status writable only by its trusted producer. An object
without verified status carries no positive or negative evidence. For `Unknown` publish
only `state`. For `Present` and `Absent` require all three status fields and at least one
current input.

| Information | Required behavior |
|---|---|
| Source | Resolve `by` through independently protected configuration to the current scope, collection and exclusive authenticated producer |
| `state` | `Present` for verified truth, `Absent` for verified falsehood, `Unknown` for insufficient evidence |
| `inputs` | Map of immutable input references to exact observed revisions. Require the source’s complete set of dependencies |
| `validUntil` | Exclusive upper bound on use of this evidence. Inputs can invalidate it earlier |

Bind the scope, authenticated source, immutable object identity, full spec and revision to
each status observation. For example, reserve one protected collection per producer,
restrict creation and status there to that producer, and prevent reassignment or
modification of the collection and its access controls. Verify the collection’s identity
on read. Fence the old producer before any reassignment and reject its surviving evidence.
The namespace string, owner reference, label, event, field manager and editable annotation
cannot establish who vouched for a fact.

The source contract defines required inputs and whether a fact covers an assignment or one
session. For session-specific facts, use a unique session principal. For assignment-wide
facts, verify the session separately against that exact assignment before use. Resolve
input contents independently, using only approved sources. The map is a set of
preconditions, never a list of URLs to contact. The verifier checks the actual domain
relationship. The adapter checks source protection, current inputs and the joins that make
observations refer to one operation. For example, two current records for different
credential versions do not combine into a release proof.

1. The source reconciler reads current inputs and establishes the fact. A missing
   dependency during startup, unavailable source or partial inventory is `Unknown`.
2. Publish the exact triple and its current status conditionally. If interrupted after
   creating the spec, the next pass observes again before setting status. Never copy
   status across object replacement.
3. Revalidate on input change or before expiry. Cap validity by every dependency and the
   approved source lifetime. Do not extend stale evidence from a cache. Publish a negative
   only from authoritative evidence. Keep it available for dependent withdrawals.
4. The reader indexes by scope, authenticated source, typed triple. Require one
   authoritative value. A conflict, expired observation, missing input, changed revision
   or uncertain clock cannot establish truth or falsehood. Reject foreign publications
   without letting them displace a protected observation.
5. Write nothing when the observation is still valid, unchanged and outside its renewal
   window. The host can schedule before renewal. Waiting for time alone does not warrant a
   new round.

When an input disappears, bind the negative to a protected end-of-assignment record or an
authoritative current inventory revision that proves absence. A revision of the vanished
input cannot serve as that proof. A failed list, missing Relationship or empty local
inventory does not establish that the real relationship ended. Distinguish evidence
expiring from a relationship whose **own** contract proves it has ended at a specified
time.

## Issue, renew and withdraw

The issuer owns the desired child. It can be a person using an authenticated client or a
reconciler acting under its own delegated identity. A reconciler derives children from
live intent and reconciles each difference. Users need not maintain a grant tree in a
checkout.

1. Authenticate the issuer at the publication boundary. Resolve exactly one current parent
   in this scope. Require its subject to equal the issuer, its `delegate` flag to be true
   and its chain to reach a current independent root. Check delegation directly. Calling
   the use check on the issuer would incorrectly reject delegate-only parents. Recheck all
   ancestors, deadlines, holder conditions and any mandatory limits on transfers. A
   delegation cannot turn an observation, a request or ordinary use into authority to
   issue grants.
2. Check the proposed child. For an exact operation verify every inherited capability
   condition. For an inherited family preserve its predicates symbolically. Evaluate
   operation-dependent restrictions for each concrete use. Unresolved restrictions never
   confer a concrete right. A recipient condition applies at use or projection, even if
   the issuer already verified it when publishing.
3. Require a live, authenticated declaration of this transfer by the issuer. Atomically
   bind the immutable child spec, scope, parent reference and authenticated creator to its
   identity. Reject caller-supplied issuer fields, foreign parent references, unverified
   copies, cycles, self-delegation and any attempt to modify a grant in place. A later
   request cannot impersonate the issuer of an existing grant.
4. Use conditional creation and read back the protected record. After a conflict or lost
   response, verify identity, creator, parent and complete spec. An identical record needs
   no write. A changed grant gets a fresh identity. Retire the earlier grant first if
   overlap is unsafe. An issuer cannot extend a parent deadline. Use the earliest deadline
   on the chain and withhold the effect when time is uncertain.
5. The issuer or independently authorized revoker can withdraw the exact child without
   needing the very grant being revoked. Retain protected evidence of withdrawal until
   dependent cleanup completes. Recheck on changes to any ancestor, input, subject
   assignment, deadline or trust binding. Continue independent work.

### Bind references and provenance

Resolve references from trusted scope configuration. A root ID must be reserved to one
immutable issuance. Preserve IDs only for continuously active, unchanged roots. A changed,
withdrawn then reintroduced, or reassigned root gets a fresh ID. Protect the reservation
history across recovery or reestablish the authority and issue new identities.

For children, use the protected resource incarnation. On Kubernetes a reference can encode
the collection, name and UID as one opaque, canonical value. Require an exact read-back
match, including the collection identity. Keep child and root references unambiguous.
Names in the examples abbreviate these bindings. A recreated object cannot regain
descendants by reusing its name.

One implementation gives each issuer exclusive publication rights in an independently
assigned collection. Provision that narrow access as part of establishing a delegator’s
identity. It authorizes proposing and withdrawing its own children only, never creating
roots, editing parents or attesting to its own qualification. Verify the collection,
authenticated writer and permitted object types. Require immutable specs, no edits by sync
identities and no untrusted path to replace the publisher, its credentials or admission
controls. Alternatively preserve the creator at trusted admission on the exact immutable
object. Enforce issuer checks on publication and independently revalidate the entire chain
on every use. Publication authority alone cannot make a grant effective. Keep foreign
claims outside the authoritative index.

### Check one live chain

Find candidate leaves for the exact principal, including direct roots. Follow parent
references iteratively. Never enumerate all possible future recipients or call the
delegators. Use a visited set per chain, with distinct identities for grants and
principals.

```text
for each candidate held by the requested recipient:
    require use on that candidate
    walk from candidate to root:
        require a current, unexpired, well-formed grant in this scope
        check its exact limit and additional conditions for C
        keep holder bound here and recipient bound to the original leaf
        check issuer conditions against every sender from here to the leaf
        if root, require membership in the verified current set and finish
        resolve its one parent and verify the authenticated child issuer
        require that issuer to be the parent subject and require parent.delegate
        reject repeats, then continue with the parent
    accept this chain only if every required check succeeded
```

An unavailable parent makes this path uncertain unless another check disproves it. A
proven revocation, expired deadline under a trusted clock, wrong issuer or cycle
disqualifies it. A lapsed holder condition suspends all dependent rights while false. If
intent must end permanently, revoke the grant. An unrelated policy revision cannot revive
a revoked ID.

To justify removal, establish complete coverage of the relevant issuers, requests and
candidate leaves. Finish all pages at consistent revisions, recheck changed inputs and
account for every path supporting the same external right. A caller can supply a candidate
for use but cannot prove completeness by omitting alternatives. An absent local replica or
incomplete index never proves revocation.

## Combine the evidence

Resolve mandatory protections outside the alternative paths. Include authenticated intent,
actual recipient, current authority, effect completeness, any required approval and
owner-specific safety checks. A grant cannot override those requirements.

```text
for each candidate path ending in use by P:
    verify each grant against the same exact C
    verify every issuer, delegation edge and restriction
    record true, false or unknown for this whole path
eligibility = any complete path
permission  = eligibility AND all mandatory checks
```

| Combination | True | False | Unknown |
|---|---|---|---|
| All requirements on a path or mandatory checks | Every check true | At least one check false | Otherwise |
| Any eligible path | At least one complete path true | Exhaustive set, every path false | Otherwise |

Return `Allowed` for true, `Blocked` for false, `Unknown` otherwise. Only `Allowed`
permits the effect. All checks use the same consistent input identities. If a necessary
join is uncertain, it cannot complete a path. Authenticated negative evidence defeats
unrelated uncertainty in the same conjunction. An unrelated uncertain alternative cannot
invalidate an independently complete path.

The empty set of eligible paths is false **only** when the current root set and relevant
candidate search are complete. A missing root set, truncated page, lost watch, uncertain
identity, exceeded search limit or omitted parent leaves the missing part unknown. A known
mismatch in the submitted request can still block that request. It cannot prove a
different existing right should be removed.

Keep the reason stable and bounded. Include the failing protection or source and what
fresh evidence is needed. Evaluate in stable leaf identity order. Return only the first
complete witness. Never disclose secrets, unrelated principals or raw provider errors to
the requester. Do not depend on map or event order.

### Reconcile external access

Use the union of requested and known owned rights, including partially written objects.
Combine all contributions to an identical external right before writing. Retain the
distinct identities of its possible sources.

| Evidence for the right | Action |
|---|---|
| Authorized, protections satisfied, object missing or different | Check projection is exact, verify ownership and current preconditions, apply a conditional difference |
| At least one justification still holds | Retain the right. Independently refuse any unauthorized new request |
| No complete justification and some alternatives remain unknown | Withhold new access. Preserve existing objects and report uncertainty |
| Every justification conclusively failed, or a prerequisite shared by all conclusively ended | Verify exact ownership, independent cleanup authority and safe withdrawal, then remove only obsolete access |

A blocked request is never a cleanup instruction. Endpoint authentication failure, missing
confirmation or inability to read a credential cannot by themselves withdraw a previously
justified right. A verified end to the exclusive assignment can disqualify all rights tied
to it even when an unrelated verifier is unavailable.

Recheck authority at the final enforcement boundary. Bind conditional writes to the actual
object identity and observed revision. Re-read after conflict, interruption or timeout.
Never replay a stale plan. A
[resource version](https://kubernetes.io/docs/reference/using-api/api-concepts/#resource-versions)
protects a conditional update of that object. It cannot freeze another object’s state. If
immediate revocation matters, serialize use and withdrawal at a common owner and prevent
every bypass. Otherwise account for in-flight work and delayed removal explicitly.

After writes or when immediate progress remains, return `Pending`. Otherwise report
`Blocked` for known obstacles, `Unknown` for insufficient evidence, or `Converged` only
after verification. Preserve independent results and operational errors. Never wait inside
a pass or rewrite unchanged status.

## Current authority and one-use decisions

### Authenticate the two inputs

Select the root source and the confirmation source separately, through trusted
configuration. Use exactly one mode per input. The mode cannot be selected by the document
or its submitter.

- **Direct.** Consume the canonical body from an authenticated, independently protected
  source. Verify the pinned publisher and exact authorized fields, including across reads.
  For a confirmation on an action request, only the approved confirmer may publish the
  decision. Bind their authenticated identity to that immutable content and the request
  instance. A caller-editable approval field or ordinary permission to submit a plan is
  insufficient.
- **Signed.** Verify the [Cryptography profile](cryptography.md#signatures) under the
  independently selected pin. Expect `application/vnd.chomage.approval-set.v1+json` for
  roots or `application/vnd.chomage.confirmation.v1+json` for a confirmation. Decode only
  the verified payload. Check the authority, scope, purpose and current revision
  independently of the envelope. Neither a valid signature nor the unsigned key hint
  proves current authority.

Both produce the same trusted inputs. In a direct-only deployment no signing component is
required. Neither source bypasses live authorization, revocation or durable one-use
consumption. Changing the selected trust boundary requires independent approval.

### One protected record per scope

Use a single namespaced `authorization.chomage.dev/v1` `ApprovalSet` named `current` in
the independently assigned authority collection. This is a machine-managed record. An
administrator reviews root grants through a trusted client. An ordinary declaration writer
cannot replace it.

| Field | Contract |
|---|---|
| `spec.document` | Padded standard base64 of the selected source’s document |
| `spec.revision` | Must equal the positive revision inside the verified body |
| `status.revision` | Policy revision to which the recorded claims belong |
| `status.claimed` | Nonempty, sorted set of spent confirmation IDs for that revision |

Require both spec fields. Status is absent before the first claim. Whenever present it
must contain both status fields. Storage can validate transitions without decoding the
document. Always check `spec.revision` against the authenticated revision when reading. A
status revision may lag. Use the authenticated head for policy identity. Inserting a claim
changes the record’s storage version without changing that head.

The trusted binding selects one authority store, immutable record identity, publisher
identity and scope. Require current consistent reads, durable conditional updates and
protection against rollback or competing copies. Keep the claims out of user declarations
and automatic synchronization. Losing status can mean losing evidence that an approval was
spent.

| Operation | Exact effect on this record |
|---|---|
| Read | Verify the current set, record identity and storage version. A future status revision is invalid |
| Activate | Trusted setup replaces only the spec with the next authenticated revision. Prior status is preserved |
| Claim | A designated effect owner inserts exactly one unused confirmation ID through the status subresource against the same observed record |

**Claim only under the verified current head.** If the status revision equals the active
revision, retain every previous ID and insert one. If status is absent on a continuously
protected record, or its revision is older, the first claim writes the active revision and
a singleton set. No separate reset is needed. Two first claimants race the same
conditional write. The loser must observe again.

The effect owner verifies the complete authenticated confirmation. The store sees only its
ID and enforces the authenticated writer, record preconditions, capacity and allowed
transition. An inserted ID can prevent use but cannot authorize dispatch. Claimants are
trusted for availability. They cannot change policy or erase another claim under the
active revision.

- Initialize once under independent authority, with a verified revision 1. Authenticate
  and pin the resulting record. A missing record is never a request to initialize. An
  ordinary read or claim needs no private signing key.
- Under the same authority, activate an explicitly approved replacement only after
  verifying the type, trusted issuer, scope, complete schema and next revision. Check the
  expected predecessor at commit. A competing activation must be resolved from the winning
  record. Never resubmit the losing policy against a different predecessor automatically.
- If the intended head is already current, verify it and leave **all** claims unchanged.
  Re-encoding a document is never an activation. The same revision with different content
  conflicts. A corrupt candidate never means “no grants.” Preserve a previously verified
  set only if it can still be established as current.
- In a disposable environment a trusted input may supply the current authenticated set and
  proof of freshness for that pass. Independent reconcilers receive the protected view
  through Resources. A disposable replica, checkout alone or in-memory cache cannot serve
  as the consumption authority. Disable claims if no durable authority is reachable.

Prior decisions can remain authentic after policy changes. The
[TUF specification](https://theupdateframework.github.io/specification/latest/)
illustrates the distinction between signatures and rollback protection. Here the trusted
current store supplies freshness. A revision printed inside a replayable snapshot is
insufficient.

### Enforce the record on Kubernetes

This binding applies only to a protected, durable API. Use the native
[status subresource](https://kubernetes.io/docs/tasks/extend-kubernetes/custom-resources/custom-resource-definitions/#status-subresource)
to separate writers.

- Limit
  [RBAC](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#referring-to-resources)
  to `resourceNames: ["current"]` in the assigned namespace. Claimants receive `get` on
  `approvalsets` and `update` on `approvalsets/status` only. Trusted activation receives
  `get` and `update` on `approvalsets`. Provision initial creation separately. Exclude
  patch, deletion, replacement, impersonation and control over the namespace, definition,
  admission, issuer or other identities.
- Use conditional updates with the observed UID and resourceVersion. An update to the main
  endpoint cannot set status. A status update cannot replace the active policy. Never use
  apply, upsert or blind retry for a claim.
- Require positive integer revisions up to `2^53 - 1`. Define `claimed` with
  `x-kubernetes-list-type: set`, 1 to 4,096 items, each matching `^[0-9a-f]{32}$`. Bound
  `document` to 524,288 base64 characters. Use one served storage version. Protect the
  schema and every write route independently of both clients.

Use two
[CEL validation rules](https://kubernetes.io/docs/tasks/extend-kubernetes/custom-resources/custom-resource-definitions/#validation-rules)
at the **object root**, each with a short `message`. Putting the transition only under the
optional status field can miss its removal. The first requires a
[sorted set](https://kubernetes.io/docs/reference/using-api/cel/) for a current or earlier
revision.

```text
!has(self.status) || (self.status.revision <= self.spec.revision &&
  self.status.claimed.isSorted())
```

The second requires a single insertion on a claim or a single revision advance on
activation. Set union verifies that no ID disappeared. A first claim may replace only an
obsolete set. A no-op needs no update. Provenance and revision verification remain the
responsibility of the trusted clients.

```text
self.spec == oldSelf.spec
  ? has(self.status) && self.status.revision == self.spec.revision &&
    ((!has(oldSelf.status) || oldSelf.status.revision < self.spec.revision)
      ? self.status.claimed.size() == 1
      : self.status.claimed.size() == oldSelf.status.claimed.size() + 1 &&
        self.status.claimed + oldSelf.status.claimed == self.status.claimed)
  : self.spec.revision == oldSelf.spec.revision + 1 &&
    self.spec.document != oldSelf.spec.document &&
    has(self.status) == has(oldSelf.status) &&
    (!has(self.status) || self.status == oldSelf.status)
```

Before enabling claims, verify both update paths on the target API version. On `/status`,
reject attempts to omit the status, replace it with null or an empty object, change a
spent ID, or claim against an old revision. Verify that a status writer cannot change the
spec or ownership. If these guarantees or storage continuity are unavailable, disable
claims. This protects the authority record independently of the
[RBAC writer’s admission guard](kubernetes-rbac.md).

### Confirm irreversible loss

The action owner must determine recoverability. Unknown recoverability stops the
operation. For proven irreversible loss require both the ordinary path and a separate
authenticated confirmation. A permission to maintain or withdraw an object does not waive
this requirement.

Select the confirmation source independently of root publication. Bind it to a separately
approved authority for this exact effect. Use the same typed decision whether delivered
directly or in a signed envelope. Require these fields in order.

| Field | Verified value |
|---|---|
| `head` | Current authenticated set digest, binding scope, issuer and revision |
| `id` | Fresh random 128-bit identifier from `crypto/rand` encoded as 32 lower-case hex digits |
| `executor` | Authenticated principal that can dispatch this operation |
| `session` | Fresh nonreusable identity of the protected execution session |
| `capability` | Exact normalized action and target |
| `change` | SHA-256 digest of the complete reviewed plan bytes, in lower-case hex |
| `issuedAt`, `expiresAt` | UTC instants for this session, at most ten minutes apart |

The action owner defines a deterministic, versioned encoding of the plan. Include original
requester, actual executor, immutable target identity, observed starting state and
version, desired difference, preconditions and irreversible consequences. Present these
exact details for review. Resolve names before review. Reject any material omitted from
the plan or changed afterward. Never substitute a digest of a secret or a human summary
for the plan.

For a local action, supply the authenticated confirmation to the owner in process. Across
processes, the domain publishes the reviewable, non-secret plan and session on its own
protected request through Resources. A trusted client independently reconstructs the exact
proposed effect before confirming. It conditionally attaches the confirmation to that
request through an authorized edit. Do not send the password or signing key.

Bind the immutable request identity and exact intent in the plan. Exclude the confirmation
itself and transport bookkeeping. Attaching the confirmation changes the request’s storage
revision and must not change its reviewed meaning. Use the latest request revision for
subsequent conditional writes. The executor checks the current intent, authority and
actual target again. Neither a status description nor a client-supplied digest can replace
the executor’s own comparison.

Require trusted time bounds wholly inside `[issuedAt, expiresAt)` and the active session.
Refuse an uncertain deadline. The pure checker can validate eligibility. It cannot consume
the approval.

```text
observe actual target, authority, session and plan
if already satisfied, verify and stop without claiming
verify all ordinary protections and the exact authenticated confirmation
conditionally insert its unused ID into this same authority record
only the acknowledged winner may proceed in this invocation
recheck head, session, eligibility, time, identity and plan preconditions
dispatch the exact conditional operation once
observe the target to establish the outcome
```

Require an acknowledgement of this invocation’s
**committed transition from absent to present**. A
[dry run](https://kubernetes.io/docs/reference/using-api/api-concepts/#make-a-dry-run-request),
a later read, a no-op update or success synthesized by a retry helper cannot establish
that. Verify the committed response identifies the original record, unchanged spec, active
status revision and precisely the expected addition to the **current revision’s** IDs.
After claiming, require that acknowledgement and the same active head. Recheck all other
conditions without requiring the ID to be unused again. Another claim under the same head
may have changed the storage revision.

1. A definite conflict before claiming requires a fresh read and full comparison. An ID
   already present is spent. Its presence is never permission to proceed, even for the
   same executor.
2. On uncertain claim, cancellation or loss of the acknowledgement, do not dispatch.
   Resolve the outstanding write and observe the target before considering new authority.
   An acknowledged claim followed by a failed recheck is also spent.
3. Disable hidden retries or redirects for nonrepeatable operations. If the provider
   cannot enforce a single conditional operation or rule out duplicate execution, refuse
   automatic dispatch. The claim guarantees at most one authorized dispatch per ID. It
   cannot guarantee that an external operation succeeded.
4. After an interrupted or ambiguous dispatch, observe the actual target and any
   outstanding provider operation. Never retry under that ID. Even a new approval must
   wait until the prior effect and any operation still in flight are resolved.
5. Serialize conflicting target changes at their owner or through enforceable target
   preconditions. Two different confirmations are independent. If the provider cannot
   enforce the observed starting state, the owner needs exclusive control or must stop.

An approval change prevents a later claim against the old record. It cannot cancel an
external operation already dispatched. Where withdrawal must exclude even a concurrent
dispatch, first prevent new use and drain existing executors before switching authority. A
read immediately before a network call is not a distributed transaction.

### Rotation and recovery

Advance the head on a policy change. Check all grants against the current roots. Keep
children of continuously active unchanged roots. A changed root requires new grants, which
authorized issuers can reconcile from continuing intent. Invalidate old confirmations.
Ordinary grants cannot change the approved publisher, verification key or storage binding.

A snapshot from **earlier in the same revision** can contain authentic policy and still
omit spent IDs. A UID, timestamp, hash and successful decryption cannot detect this alone.
Require storage that cannot roll back, or a separately enforced recovery barrier that
prevents any use of restored state before reestablishment.

Treat changing the authority source or signing pin or restoring an untrusted store as an
**independent trust decision**, outside ordinary activation.

1. Prevent use of both bindings. Fence the old authority and all executors.
   **Before serving a restore**, isolate affected workloads and identities from their
   targets. A restored native binding or copied credential can work independently of the
   checker. Resolve in-flight dispatches. Establish the latest intended policy
   independently.
2. Authorize the exact replacement scope binding, store identity, new authority identity
   and authenticated head outside the affected system. Preserve the trust scope. Verify
   using the newly selected source. For planned rotation with proven continuity advance
   the revision. If the last revision cannot be trusted or the counter is exhausted, use a
   never-before-used issuer identity and initialize a new protected record at revision 1.
   No previous head may recur.
3. Read back the exact replacement and retire the previous authority binding. Allow only
   independent recovery owners to resume under the verified authority. If cutover is
   interrupted, keep normal use disabled.
4. Require fresh confirmations. Requalify current assignments and independently verify or
   withdraw surviving external rights, credentials and sessions. Release each isolated
   identity only after its access is safe. If isolation is impossible, refuse automatic
   resumption. An earlier document or missing claim never proves non-use.

## Input and execution limits

These are implementation bounds, invisible in ordinary declarations.

- Use typed Go structs. For policy and confirmation documents use compact
  [`encoding/json.Marshal`](https://pkg.go.dev/encoding/json#Marshal) in the field order
  above and in the examples. Use explicit JSON tags, omit only declared optional fields
  and use sorted map keys. Require the exact same bytes on strict re-encoding of the
  decoded typed body. Authenticate original bytes first. Never normalize untrusted bytes
  into a different decision.
- Reject duplicate or unknown keys, case variants, nulls, invalid UTF-8, trailing data,
  invalid unions, empty identifiers, unsupported versions and out-of-range values. Use
  positive revisions up to `2^53 - 1`. Use UTC `YYYY-MM-DDTHH:MM:SSZ` with exact parsing
  and round-trip equality.
- Use nonempty printable ASCII without whitespace or `*` for opaque identifiers, at most
  256 bytes each. Each owner checks its own narrower canonical format. Allow at most 32
  target fields and 64 input references per observation. Treat revision strings as opaque.
  Treat every value as data. Limit references to independently approved sources.
- Bound decision bodies to 256 KiB and DSSE envelopes to 384 KiB before expensive work.
  Check decoded and encoded lengths. Reject noncanonical base64 in the outer resource
  field. Follow [Cryptography](cryptography.md#signatures) for the DSSE fields inside it.
- Allow at most 256 roots per set, 32 requirements per grant and 4,096 spent IDs per head.
  At capacity refuse further claims until an approved fresh head is established. Ordinary
  reads and identical approvals must preserve the ledger.
- Index grants by immutable identity and by subject. Bound work per decision, including
  ancestor reads, bytes and time. Use an iterative walk and memoize only within the same
  verified snapshot and recipient context. There is no policy depth field. Exhausted
  budget or incomplete search yields `Unknown` for unresolved alternatives. No partial
  chain can authorize or prove withdrawal. A separate complete path can still authorize if
  mandatory checks pass.
- Validate
  [structural resource schemas](https://kubernetes.io/docs/tasks/extend-kubernetes/custom-resources/custom-resource-definitions/#specifying-a-structural-schema),
  status ownership and immutable fields at publication. Verify security-sensitive bindings
  again on read. Use typed objects for both endpoint variants so the wire format has no
  string-or-object ambiguity. Use distinct protected sources for evidence that must remain
  independent.

## Integration fixtures

### Future API

Use the exact `P = p-7` and C from the Relationship example and the first root and child
above. Supply verified origin, the protected `resources.chomage.dev/v1/requests` intent,
the API assignment and family membership. The
[RBAC writer and guard](kubernetes-rbac.md#exchange-contract) independently construct this
evidence. Each must verify that the role, subject, API, namespace and combined power
correspond to that same assignment. A replacement API owner or an unrelated subject does
not qualify by sharing the publisher.

After creation, Kubernetes authenticates and authorizes actual requests under its
configured controls. No library call occurs in the request path solely because a Role was
derived. A right requiring a condition at each use must remain with an owner that can
enforce it.

### New action and new verifier

In the [backup example](../authorization.md#include-future-operations), the root grant
predates both the snapshot action and the software reporting its effects. It names a
trusted classifier for `(C, backup.example/belongsTo, approved-backups)`. A separate
requirement verifies that P may act on the exact source in C. The owner checks every
additional effect, including access to the data.

A new verifier can contribute evidence through Resources. The pinned classifier must have
prior authority to use such evidence. It verifies the contributor’s protected identity,
assignment, inputs and effective bounds. For example, check that the assigned repository
itself enforces creation at the approved destination with no overwrite or removal. Bind
the input revisions to the current operation and publisher. The classifier publishes the
existing relationship under **its own** authority and remains responsible for it.

The new implementation needs no checker change or individual approval inside those bounds.
A same-origin component cannot classify another owner’s operation. An assertion of safety
without an enforceable limit cannot qualify. Delegation of use never authorizes selecting
trusted sources. A genuinely new authority or broader mandate requires an independent
trust decision.

### Credential release

Use the four observations in [Credentials](credentials.md#connect-the-observations). Each
row maps directly to one requirement with its own `by`. Selection and committed
publication bind C to the fixed approved owner. Assignment and effective provider
privileges bind P to C. Join the four observations on their actual common inputs.
Publication identifies the exact version, sealed bytes and custody plan. The current
provider observation must link them, the account and credentials to this recipient
assignment. Earlier publication need not identify future recipients.

Check the authenticated recipient’s `credentials.chomage.dev/v1/receive` against
`{scope, owner, key}`. Separately check the designated custodian’s
[opening permission](cryptography.md#which-permission-protects-an-opening) against the
exact `{scope, handle, purpose, record}`. Enforce both before opening and again before
publication. Permission to perform a domain operation through an owner conveys neither
permission. No grant manufactures the key material or limits the powers of a copied bearer
token.

### Acceptance checks

Test the checker as a deterministic function, then the adapter with protected source
fixtures and the authority store with forced races. Use synthetic identities, disposable
test material and no live infrastructure.

| Case | Required result |
|---|---|
| Fresh recipient and new operation inside both approved boundaries | Allowed without a new root or human interaction |
| Same source, different assigned endpoint, owner, release or capability | No cross-assignment, even with separate valid origin and family facts |
| New action and previously unseen contributor | Accept only the approved classifier’s independently checked relationship. Reject a contributor claiming another assignment |
| New action without trusted family membership | No permission from a matching name, prefix or self-attestation |
| Verified use-only recipient | It can exercise the exact right but cannot add a successor |
| Delegate-only intermediary | Its own use fails. An authorized transfer to an eligible endpoint succeeds |
| Two partial paths, wrong issuer, cycle, missing parent or revoked ancestor | Neither path can supply the other’s missing permission |
| Reordered target keys, changed target value, string resembling a placeholder | Order is irrelevant. Values and term types must match exactly |
| Stale positive, stale negative or conflicting observation | No grant or deletion from that observation |
| One complete path and unrelated missing evidence | Allowed when every mandatory protection passes |
| One false and one unknown requirement on a single path | That path fails. An alternative unknown path still prevents exhaustive withdrawal |
| Unknown safety check or denied new request with a valid existing right | Withhold the requested operation. Preserve the existing right |
| Confirmed end of an assignment required by every path | Independently authorized cleanup can proceed despite unrelated missing facts |
| Missing current set versus authenticated empty current set | Unknown versus no standing paths |
| Same principals and grants under protected and signed profiles | Identical decisions. A failed signature never triggers unsigned fallback |
| Deep chain and new child requirements | Every ancestor remains binding. Resource exhaustion gives Unknown, never shorter authorization |
| Delegator qualifies but the intended recipient does not | The holder’s facts never substitute for the final recipient’s |
| Two qualifying senders and a third outside the approved delegation group | The third cannot pass on the right. Loss of either earlier sender’s qualification invalidates the path |
| A revoked parent is recreated with the same name | Descendants of the old issuance stay invalid. A separate live chain can still justify access |
| Unrelated root edit | Preserve children under unchanged roots. Old confirmations cannot be consumed against a new head |
| Same signed content in both supported DSSE encodings | Same head or confirmation ID. A second presentation cannot reopen an authorization |
| Withdrawal racing a claim, or two concurrent claimants | No claim against a superseded head. At most one acknowledged winner per ID |
| Dry run, duplicate presentation, no-op update or second ID under the same head | Only an acknowledged insertion can proceed. A different ID does not invalidate it |
| Response lost after claim or interruption after dispatch | No automatic retry. Observe the target and outstanding operations |
| Restored same-head snapshot without claims, untrusted replacement pin | No use until independent recovery protects against replay |
| Claim omits status, drops an active ID, changes metadata or substitutes a different ID | No removal or change of ownership. No dispatch on a mismatched response |
| Full prior set, two policy activations, two simultaneous first claims | Each activation preserves old status. Only one first write wins. A distinct second claim must preserve the winner’s ID |
| Planned rotation, lost revision history or interruption during signer replacement | Fresh authority selected independently. No use while the authority is ambiguous |
| Attaching a confirmation changes only the resource version | The original plan still matches. A simultaneous intent or target change invalidates it |
| Other authority, executor, target, time window, session or plan | Refuse the confirmation even if the signature is authentic |
| Application restart or repeated converged round | Reconstruct from proven inputs. No rewrite, renewed privilege or prompt solely from a restart |

Review the enforcement boundary with each integration. A successful decision test alone
proves nothing about who can bypass the owner, edit its evidence, replace its code, retain
old credentials or continue using an existing external grant.
