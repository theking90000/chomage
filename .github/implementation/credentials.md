# Implement Credentials

> **Scope.** This guide assumes both Key and Delivery. A
> [different custody arrangement](../design/examples/infrastructure/custody.md)
> can change which of these interactions is needed.

Start with the [design](../credentials.md). The objective is observable. After an
authorized request, the right process can authenticate as the intended provider identity.
An unrelated process, a caller requesting only a domain operation and an operator that
merely moves encrypted resources must not receive the credential.

## Boundaries

| Owner | Owns | Evidence of success |
|---|---|---|
| Domain | Why a credential exists, its intended account and authority, active selection, provider changes and consumer adoption | Verified operation by the intended consumer against the expected provider |
| Credentials | Immutable sealed versions and protected release of an exact version | Verified durable record and an exact response for the authorized request |
| Authorization | Evaluate the caller, capability and current evidence | One complete allowed path for each required effect |
| Cryptography | Seal and open bytes in an exact context using selected identities | Fully verified result under the intended handle and context |
| Resources | Authenticated publication, protected readers and writers, conditional changes | Current object and protected provenance at the observed revision |

A domain can be implemented independently and supply a stable owner reference. Credentials
does not import Editor, Machine, a provider SDK, a repository client or a universal list
of credential types. Use the existing Base contracts, the Resources client environment,
normal resource definitions and ordinary rounds. Keep native transport in the entry point.

The release mechanism is a library and a reconciler per custody boundary. Never assemble
every decryption key in a default cluster service. A recipient uses a local helper in its
own process. Independent reconcilers share only resources. Do not send plaintext to a
child through a command line, environment, serialized context, status, files, process
result or secondary service.

## Two records

Use namespaced `credentials.chomage.dev/v1` resources. The trusted configuration selects a
custody scope and one protected collection for it. Scope identifies a durable trust domain
across recovery. Never derive it from a caller-selected URL or namespace label. Each Key
and corresponding Delivery live in that collection. A recipient need not run there.

### Key

Record durable, independently managed material. Never persist a stream of renewable
provider sessions as recovery versions. A domain can use a non-exportable provider key or
mint a short-lived credential through a trusted identity. Keep its authority, renewal and
revocation with that provider. If no reusable bytes must change hands, do not introduce a
Delivery. Preserve the means of reestablishing access independently.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Key
metadata:
  name: git-writer-1
spec:
  owner: editor/writer
  sealed: <sealed recovery material>
```

- `metadata.name` is a permanently reserved version name in the scope. It has no ordering
  semantics. Never reuse it, including after uninstall or restoration.
- `spec.owner` is a required opaque, immutable reference to **one** independently assigned
  purpose, including its durable owner. The readable name above abbreviates that
  reference. A purpose cannot silently change tenants, repositories, provider accounts or
  privilege limits.
- `spec.sealed` is a required base64 encoding of a sealed record. Its plaintext is the
  provider’s exact byte string. No encoding conversion, trimming or parsing by
  Credentials. A structured credential can be serialized by its domain into those bytes.
- The trusted record is immutable. No mutable `active`, ACL, consumer list or unencrypted
  fallback. Use a new version for new material or different custody. A change to the
  recipient set alone does not rotate the provider credential. Keep the provider’s stable
  credential identifier distinct from the Key version name. Never use a digest of a
  low-entropy secret as an identifier.

Persist one canonical encrypted record in an independently recoverable store. A resource
visible in a running inventory can be a projection of that record. Its disappearance does
not prove loss of the durable copy. No package name, editable annotation or local
appearance proves authority to create or open a Key.

### Delivery

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Delivery
metadata:
  name: request-example
spec:
  key: git-writer-1
  recipientKey: <verified public key>
status:
  sealed: <response encrypted for this recipient>
```

The recipient creates the resource **without status**. `spec.key` is an exact local Key
name, never a secret, path, selector, mutable alias or endpoint. `spec.recipientKey` is
one public encryption recipient in the approved canonical format. The request lifetime is
bounded. Use a maximum of ten minutes from trusted creation time, further limited by the
current assignment and approval. This bounds the window for release. No removal or expiry
mechanism can recall published material.

Take time from a trusted observation, accept no caller-provided deadline, and use the
earliest limit. Apply the clock uncertainty margin conservatively. Withhold delivery when
the time boundary is uncertain.

The custodian writes the optional `status.sealed` once through the protected status
subresource. A present response is a base64 encoded encrypted envelope for this session
alone. It never contains plaintext or a reusable unwrapping secret. The examples use
placeholders, not actual ciphertext. The response is a delivery, not proof of provider
access, consumer readiness or ongoing authority.

Validate both resources structurally. Require exactly the stated spec fields and no
additional fields. Reject empty, oversized, malformed or noncanonical payloads before
expensive operations. Allow at most 64 KiB of credential bytes, 256 KiB of decoded sealed
data and 8 KiB for a public recipient. Bound lengths before and after base64 decoding. Use
strict padded standard base64 for binary fields. Reject unknown versions and private
recipient encodings. Validate the public recipient with Cryptography. Require lower-case
DNS subdomain names up to 253 characters for Key names and `spec.key`. The owner is a
distinct opaque string, 1–256 ASCII characters matching `[a-z0-9][a-z0-9._/-]*` over the
entire value. Never treat it as a path or normalize it. Match identical bytes in the Key,
approvals, observations and envelope context.

Use a protected API enforcing immutable specs, authenticated creators, authorized readers,
write-once responses, revision preconditions and controlled removal. Deny caller-supplied
responses on create, status reset, bypass through patch or replacement, and
caller-supplied ownership or finalizers. A schema alone cannot authenticate a creator. If
the inventory cannot isolate these authorities, treat the execution environment as one
trusted participant. Do not promise protection between holders of the same privileged
credentials.

## Required inputs

The domain supplies these facts to the release decision through protected resources. These
are adapters on current observations, not additional user-facing resource types.

| Fact | Required information |
|---|---|
| Selection | Current owner, intended provider account and purpose, exact allowed version and role in the transition |
| Recovery publication | Immutable version, sealed bytes, trusted issuer and read-back proof of durable publication |
| Holder | Authenticated principal, current verified release or session, and authorization to receive this version |
| Custody | Designated releaser for this Key, protected opening identity and availability of that authority |
| Request | Scope, exact immutable object identity, trusted creation time, authenticated creator, protected public recipient and immutable spec |
| Authority | Current approvals, trusted relationships and mandatory protections for each effect |

The consumer requests only for itself. Authenticate the creating principal at the resource
boundary and bind its public delivery key to that exact principal and current session. A
signed workload assignment or an independently authenticated resource admission record can
supply this binding. An editable spec field cannot. Protect the record across updates and
reads. A reader must distinguish deletion and recreation with the same name. An unknown
publisher, untrusted key binding or uncertain clock cannot justify a release.

A concrete Resources adapter must verify the protected provenance on read. For example, on
Kubernetes, bind the authenticated creator to a reserved immutable identity annotation at
admission, enforce the exact allowed status writer and record the authenticated producer
on the same conditional status write. Validate against stable authenticated identities and
the request UID, never a self-asserted annotation or field manager. If the status endpoint
cannot atomically record producer metadata, derive the sole allowed writer from an
immutable, independently protected assignment valid for that request. Never accept a
change of writer on an existing request. Use a new request after handoff. Fail closed if a
privileged co-tenant could forge either source.

The domain approves the actual set of effective holders. This includes the importer, any
online custodian sealed into the record, code that can obtain the opened value, and anyone
who controls those processes or their private keys. A general operator must not control
the recipient’s code, trust or keys if it is meant to be excluded.

### Connect the observations

Use these protected relationship conventions at the Resources boundary. For example, let
`P` be the authenticated Machine reconciler assigned to one host and `C` its requested
`receive` capability with target `{scope: home, owner: machine/ssh, key: host-access-b}`.
The example names stand for immutable references. A new domain can use the same contract
with its own publishers.

| Source | Subject | Relation | Object | Protected inputs |
|---|---|---|---|---|
| Domain owner | C | `credentials.chomage.dev/v1/selected` | `machine/ssh` | Exact owner revision, authorized provider binding, credential identity and purpose |
| Durable publisher | C | `credentials.chomage.dev/v1/committed` | `machine/ssh` | Approved producer, provider credential identity, custody plan, committed revision and SHA-256 of sealed bytes |
| Independent recipient verifier | P | `credentials.chomage.dev/v1/assigned` | C | Verified code, current account and exclusive session |
| Provider verifier | P | `credentials.chomage.dev/v1/withinScope` | C | Exact committed credential, audience, effective provider powers and recipient assignment |

All four observations must agree before release. Join the selection and commit by exact
scope, owner, Key, provider account and credential identity. Compare the sealed digest to
the actual encrypted record. The provider observation binds that digest and credential
identity to this exact verified recipient assignment. If the provider offers no stable ID,
require an equivalent independently verified binding to the exact material. Do not
silently substitute an account name.

A [delegated grant](authorization.md#inherit-restrictions-by-intersection) can add
conditions, but must preserve these checks on the final recipient. Permission to arrange
delivery cannot replace permission to receive or open the material. Authenticate the grant
chain through the selected source. A trust decision about a publisher does not establish
custody.

A standing approval may cover replacements under that owner while the required
observations agree. The owner selects the version in its own authoritative resource. The
publisher reads back the committed record and checks the authorized producer. The verifier
of the recipient cannot be controlled by the requester. The provider owner must confirm
that the authority is safe for this holder. All requirements must be true for the same
key, purpose and current assignment. Use trusted configuration to select sources. A
user-supplied reference to the verifier does not select it.

Before a release, match the exact Delivery creator and immutable spec to that session, not
merely to the Machine name. Candidate test authorization is separate and must identify the
authorized test recipient. A proven negative eliminates its path. Stale or incomplete
producer or provider evidence cannot authorize a new disclosure.

### Capabilities

Use the [Authorization](../authorization.md) checker with the following domain-owned
actions. Scope every target to the current trust domain. Only the owner may map its own
stable purpose to a provider account. Approval of a package installation alone confers no
right to that account’s credential.

| Caller | Check | Exact target and effect |
|---|---|---|
| Importer or authorized producer | `credentials.chomage.dev/v1/provision` | `{scope, owner, key, custody}` for this new version and approved immutable plan |
| Authorized custodian | Cryptography’s open permission | The precise handle and record context selected for this version |
| Actual recipient | `credentials.chomage.dev/v1/receive` | `{scope, owner, key}` for the current authenticated request |
| Application caller | Action owned by its domain | Only the intended operation, including the resolved account, destination and consequences |
| Resource readers and writers | Resources permissions | Their own exact observations, requests and authorized writes |

An approval for a particular version applies to that version only. To authorize future
rotations, use a protected relationship tying the concrete capability to the approved,
independently verified owner and unchanged scope. Bind any authorized recipient conditions
to the same selection. Do not infer this from a common name prefix. A new customer,
broader repository scope or a different provider identity must independently qualify.

Classify **all** effective privileges of the real credential before any disclosure,
including sealing for a new custodian. Use a fresh provider observation or independently
enforced upper bound tied to the exact credential and destination. The initial importer or
isolated verifier must already be trusted for its greatest possible authority. If the
provider cannot establish a safe bound, restrict to approved recovery custody or refuse
issuance. Before any planned change of powers, including first activation, verify that
**all existing and potential holders** are authorized for the resulting powers. Permit an
approved transition within that bound. On unapproved drift, stop new delivery and require
provider-side containment of prior copies.

A temporary Delivery inventory cannot prove who still has a copy. Across every Key version
representing the same provider credential, include past recipients, possible deliveries,
former custodians and holders of retained envelopes. When exact history is unavailable,
assume everyone ever eligible could still hold it. If that set or its continuing authority
cannot be proven, forbid any expansion of this credential’s powers. Use a distinct
provider credential with its own independently approved limits and verify retirement of
the old one and its sessions. This requires no delivery journal.

A custodian must have the physical opening authority and be the designated releaser.
Possession of that private authority makes the custodian trusted for every record it can
open. A software check cannot reduce the power of a copied key. Individualized custody,
provider permissions and isolation set the upper bound. Receiving a credential is a
different decision from permission to perform an operation through its owner.

A holder of a static
[bearer token](https://datatracker.ietf.org/doc/html/rfc6750#section-1.2) may exercise its
real provider scope outside Chomage. Never deliver a broader credential to satisfy a
narrower operation. Use a narrowly authorized service that verifies the entire request and
authenticates to a fixed trusted destination, or obtain a provider-issued credential with
the required limits. If neither exists, refuse the request. Reject arbitrary commands,
forwarding destinations and unverified redirects.

## Enrollment and first use

Provisioning is a separate authorized effect from normal delivery. A missing Key is never
a request to generate one.

The independently trusted checkout preserves the version reservation, purpose binding,
authorized producer, provider credential reference, exact custody plan and sealed version,
plus the domain’s selected, prospective and retiring references. These facts can be in
existing domain records. They are not another user-managed credential object. Preserve the
plan used by each version, including past recipient references needed to reconstruct the
original context. Permanent reservations survive uninstall and any separately authorized
destruction. Do not retain sensitive material in a reservation tombstone.

A reservation names the independently authorized issuance attempt. Allocate it by a
conditional durable edit before any effect. Resolve publication and abandonment as
mutually exclusive changes against the same current reservation and revision. If the
selected store cannot enforce that, do not automate concurrent issuance or orphan cleanup.

1. The owner resolves the purpose to the exact provider identity, intended authority,
   version name and independently approved custody plan. Verify the proposed release
   scope, recipient set and origin. Require an authenticated affirmative request to create
   or import this version, including under a standing rule. The trusted editor or provider
   owner supplies it.
2. Verify the independent publisher and cleanup paths before creating anything externally.
   Read the authoritative recovery store at a verified revision. If the exact committed
   version exists, validate and reuse it. On a conflict, preserve it and block. A missing
   previously active version means restore it. Unavailable history never establishes a
   first issuance.
3. For an authorized new version, an isolated importer or generator obtains the material
   through a trusted channel. That principal is a holder. Never accept plaintext from a
   declarative spec, command argument, process environment, clipboard log, diagnostic or
   ordinary status. Domain-specific generation and provider interaction remain with the
   designated owner.
4. Seal exactly once for the durable recovery recipient and any explicitly selected online
   custodian. Recheck the observed revision and conditionally publish the encrypted Key.
   Read it back from durable storage, verify the authenticated source and compare scope,
   name, owner and exact sealed bytes. Only then make it available for normal use.
5. On uncertain publication or concurrent creation, resolve the reserved version against
   the authoritative store before retrying. Never overwrite another candidate. If the
   outcome cannot be established, report `Unknown`. Resolve abandoned provider effects
   before trying another issuance.

In a versioned store, for example, reserve one attempt in a protected revision. A single
conditional edit either publishes its Key and closes the reservation as committed, or
closes it as abandoned. Only the edit based on the still-current open reservation can win.
Re-read the winner after a lost reply. Revalidate the reservation when a change to an
unrelated record advances the shared revision. Never automatically rebase the decision
onto a newer revision.

For a private checkout the authorized publication path is a verified edit against a
reviewed revision. The running reconciler never writes Git or chooses where to put private
records. The initial trusted editor can publish independently of any in-cluster writer. A
preapproved automated publisher can perform subsequent authorized edits only within its
own limits. Without a trusted durable publisher, leave new provisioning blocked.

A public recovery recipient can seal a new version while the master is offline. Verify the
approved recovery identity was tested before use and that publication used the exact
intended recipients. A byte-for-byte read-back proves storage, not successful password
recovery. A separate offline recovery check opens the stored record and validates its
context without returning material. Do not fetch a private recovery identity to perform an
ordinary rotation.

### Issuance is sometimes an external write

Some providers activate a credential before returning a value just once. The durable owner
intent must identify the exact issuance attempt before calling them. Use a
provider-supported idempotency key and a way to discover the resulting external identity.
If the response is lost, look it up. Recover the exact value through an authorized channel
if supported. Otherwise read the latest durable decision. Another producer using the same
idempotency key may have committed the winner. If unresolved, conditionally close the
attempt to prevent later publication or selection. Require an authenticated observation of
that closure and verify the external identity is exclusively owned by it, unused,
unselected and unshared. Only then revoke that precise orphan under cleanup authority. If
the provider can still complete a delayed creation after the observation, wait for a
definitive outcome. Start any retry with fresh authority and a fresh reserved attempt.
Never invalidate the existing working credential on the basis of missing output.

If neither recovery nor unambiguous cleanup is possible, do not automate that issuance.
Require a verified provider-side import or a deliberately managed changeover. An import
does not resolve an outstanding orphan. A provider with no overlap and no recovery path
cannot offer a safe unattended cutover.

## Seal and deliver

Use the Cryptography package’s local operations. Never request the private bytes of its
opening handles. The domain supplying the operation must match the complete expected
context after opening and before returning any material.

| Envelope | Protected context | Recipients |
|---|---|---|
| Recovery record | Type `credential-key/v1`, trust scope, durable owner, immutable Key name and approved custody plan reference | Recovery plus only the designated online custodian when approved |
| Delivery response | Type `credential-delivery/v1`, trust scope, owner, Key name, immutable request identity, authenticated session principal, exact public recipient and designated releaser | One verified request recipient only |

The context is part of the encrypted content. Derive the expected values independently
from protected inputs. Use exact comparisons. Never accept a caller’s deserialized context
as the expected context. The cryptographic payload must be fully authenticated and bounded
before use. Recipient encryption alone cannot authenticate a sender. Verify the protected
publisher of both the recovery record and the response. A manually copied response has no
authority.

### Recipient

- Resolve the domain selection and current release or session assignment. If the local
  process already holds and has verified the selected version, do not request it again.
  Recheck authority before use. Clear retired material from normal use on withdrawal or
  replacement.
- When material is needed, generate a fresh private delivery identity in the receiving
  process using Cryptography. Keep its handle local and reuse it for that pending request.
  Never accept a private identity from the request. Bind the public key to the
  authenticated session via protected creation, independent of the manifest that selected
  the workload.
- Use one fixed name for retries of that session. Derive it as `d-` plus lowercase
  unpadded base32 of SHA-256 over the canonical public recipient string. A new request
  always uses a new recipient. Enforce uniqueness and compare the entire immutable spec
  and protected creator after a conflict. Record the created object identity locally for
  this session. A lost create response is resolved by reading that exact named request.
- Read a response only for the current unexpired request. Verify the publisher, original
  identity, exact key selection, session assignment, public key and all mandatory
  protections. Open under the expected delivery context. Discard the private delivery
  handle after acceptance or abandonment. The authorized holder can retain the working
  credential in process memory until replacement or exit.
- A restart without its private handle cannot use the old response. Recheck entitlement
  and submit a fresh request. Do not claim that deleting the old response prevents
  decryption by a previous recipient.

The domain verifies an actual operation against the intended provider identity. It reports
adoption of an exact Key name through its own protected observation. A write
acknowledgement, ciphertext, successful decryption or generic readiness is insufficient.
Report version references only.

### Custodian

The custodian is an authorized process with a separately provisioned opening handle. The
handle can come from an external key store or trusted user activation. Its initial
availability cannot depend on the very delivery it enables. A process holding the recovery
identity stays outside the cluster. A client unlocks it locally for a limited session,
verifies the specific request and publishes only the sealed response. Never transmit the
password to an in-cluster service.

For each authenticated Delivery, compare expected and observed state.

```text
if request is expired, retired or for a different version:
    evaluate cleanup and stop processing this request
if a response already exists:
    verify protected publisher, original request ID and immutable spec
    report the observed result without opening or publishing again
    stop processing this request
if evidence, authority or opening handle is unavailable:
    leave unfulfilled, report the missing prerequisite and stop this request
verify the durable Key, owner selection and current recipient binding
check the recipient may receive and the custodian may open this record
open locally, seal for this authenticated request, discard working copies
re-read all changing preconditions and check both permissions again
publish once against the unchanged request identity and revision
on a lost response, read before deciding whether any work remains
```

A successful publication is already a disclosure. An unknown publication outcome is a
**possible disclosure**. Reconcile from the same request and verify its current response.
If another authorized writer won the conditional update, do not replace the response. A
restarted custodian can verify the protected status source and request identity but cannot
decrypt the delivered copy. Only the recipient verifies the inner context. If the request
has disappeared, treat the intended recipient as a possible holder for revocation. Never
copy a response to a different request.

Use the protected status endpoint with the original object UID and resourceVersion. Those
preconditions only protect the request itself. A separate assignment or approval can
change without changing the request. Recheck them from authoritative sources, even when a
watch reports that it is synchronized. Check the final write at the independent resource
boundary. Reject changed spec, requester, expiry, version or release. Prevent a second
write even when a caller can issue a patch. An authorization read and an external write
cannot form a transaction across stores. An already authorized response can race
withdrawal. If even one such exposure is unacceptable, keep the credential behind a
trusted operation owner and issue no Delivery.

The same process can use an approved local opening handle without a transport envelope.
Verify the same exact recipient and opening permissions before letting it possess
material. A local helper is not an entitlement to decrypt other credentials.

### Convergence and removal

A request waiting on a user unlock, deployment or provider belongs in `Blocked` when the
obstacle is known. Missing, stale or inconsistent observations yield `Unknown`. A
temporary API failure or cancellation is an execution error. One failed request must not
cause another to be granted or removed.

A changed resource or immediate work yields `Pending` for the whole round. Re-read before
dependent actions. A waiting timer alone causes no busy loop. Recheck on credential
selection, verified recipient, policy, key handle, endorsement or provider changes.
Maintain bounded rechecks before expiry. `Converged` for delivery means the expected
response exists for the exact valid request, or its temporary publication is no longer
needed and is absent. A second converged pass writes nothing.

Do not endlessly resubmit when an approval or opener is missing. Wait for a relevant
change. The authenticated recipient can withdraw its own request. The independent cleanup
authority removes only known session objects after confirmed abandonment, withdrawal or
trusted expiry. Verify ownership and issue conditional deletion. Neither cleanup path
deletes a Key. Never place a temporary Delivery under a garbage-collection relationship
that can destroy recovery material.

## Rotate by selecting exact versions

Keep the durable transition with the owning domain. Preserve the current, candidate and
retiring Key references while needed, along with the provider identity and any
independently necessary recovery binding. These are desired selections and relationships.
Do not write progress counters or last-run flags. Alive, adopted, accepted and retired are
current observations.

| Verified state | Authorized difference | Before advancing |
|---|---|---|
| New version requested | Enroll one immutable candidate under its reserved identity | Confirm it is recoverable and belongs to the intended purpose |
| Old version still active | Establish candidate at the same provider within approved scope | Verify provider identity, actual permissions and a safe authentication using the candidate |
| Verified distinct candidate ready | Switch the owner’s selection conditionally and retain the prior reference for retirement | Re-read the authoritative selection |
| Selected version changed | Authorized consumers obtain it and verify an operation | Verify adoption by every required consumer, including infrequent jobs |
| Retirement authorized | Stop release of the old version. Revoke a distinct, unshared provider credential, end old sessions and remove obsolete deliveries | Confirm provider-side revocation, consumer health and owned cleanup |
| Transition verified | Remove completed transition references when no dependency needs them | Preserve independently required recovery records |

The owner can authorize release to a designated verifier for a candidate. This is separate
from making it the ordinary selection. Never authorize candidate delivery to everyone who
can receive the current version. An approval may cover a verified series of replacements
under the same purpose, target and maximum authority.

After interruption, rediscover the candidate and provider facts by version and stable
external identity. Verify which version each consumer really used. A generic successful
call can still be using an older session. Refuse to retire a working credential on
incomplete evidence. If rollback is authorized and the previous version is independently
confirmed safe and accepted, select it conditionally and reverify adoption. Never roll
back to a revoked or suspected compromised credential.

Check the external credential identity before retirement. If a replacement merely changed
custody of the same provider credential, withdraw the old release path and preserve the
shared provider authorization. Do not revoke an external identity still needed through
another active version. To cut off old holders, create a genuinely distinct provider
credential and verify the transition. When provider identity is uncertain, block routine
revocation.

For a single-active provider, require explicit prior authority for a cutover with an
independently usable recovery path. Prepare consumers where possible. If the switch cannot
be observed or its failure cannot be recovered, report the exact manual prerequisite and
leave the working state alone.

Emergency revocation can take priority over continuity under its own authority. Do not
wait for every consumer when that would keep a compromised credential active. Identify the
affected versions, recipients, online custodians and derived sessions. Revoke provider
access through an independent authority, prevent future delivery, isolate holders and
establish replacements. Continue to verify provider and consumer effects separately.

### Withdrawal of the owner

Verified withdrawal of the owning purpose ends selection eligibility. Preserve the
retirement references and exact external identities until cleanup is verified. An
independent authority must be able to revoke the owned provider credential and retire
active sessions after the original owner disappears. It needs authority to revoke, not
permission to receive the obsolete credential. Recheck all dependencies before retiring a
shared credential. Unknown owner state prevents a new disclosure and proves no withdrawal.
A recreated owner with the same name must requalify and cannot inherit the prior binding.

A protected local recovery action may inspect or restore encrypted data without current
online approval evidence. Normal publication, opening for another principal and external
writes still require current authority. A local recovery operation is never an implicit
handoff to a remote process.

### Four different outcomes

| Intent | Required evidence | What it cannot prove |
|---|---|---|
| Stop future delivery | Every applicable path withdrawn, no active releaser or in-flight publication left unaccounted for | No past recipient has a copy |
| Revoke external access | Provider no longer accepts the credential and derived sessions are retired | Local copies have disappeared |
| Change custody | New sealed version opens for the intended recipients under verified custody | Previous envelopes or exposed provider credentials became unusable |
| Destroy recovery material | Independently authorized destruction of the exact irrecoverable data and verification against actual storage | Erasure of unknown copies, clones or backups |

A provider-side confirmation can be delayed by caches, sessions or independent grants.
Test a new connection and an existing authenticated session separately. Expiration can
deny the next authentication while leaving the first session usable. A failed operation
may indicate a network or identity problem rather than revocation. Verify provider
identity and the precise credential version through authoritative observations. An offline
key replacement or a rewrite of ciphertext cannot revoke an external credential. The
normal reconciler has no authority to purge history or delete recovery material.

## Concrete handoffs

### Editor

A distribution without the Editor needs no writer Key. When selected, the Editor domain
resolves the repository and writer purpose. The initial local import and publication must
use a trusted channel independent of the Editor. Never use the writer credential to
approve its own delivery, verify its own release or unlock itself.

The Editor’s delivery authorization covers one verified recipient with the exact code,
account and repository scope. Its callers require authorization for individual changes.
Verify the proposed revision, full old and new values and all indirect effects before
publishing. Do not expose a credential to a caller that needs only one edit.

A writer able to update arbitrary repository content could change the selection it depends
on. Protect trusted code, approval revisions, owner mappings and recipient verification
with independent checks outside that writer’s reach. Isolate custody from every principal
able to replace or inspect the recipient. The design offers no secrecy from an
administrator who can read the holder’s process or impersonate it.

### Machine

The Machine domain selects or generates an authorized SSH identity and verifies the
intended machine. Credentials handles the private material as opaque bytes. With overlap,
install a new public key on the verified machine, authenticate with the corresponding new
version, verify adoption and only then retire the previous authorization. Check the
expected server identity on every connection. A client asking the Machine owner for one
operation needs no SSH private key.

### A workload that only understands a Kubernetes Secret

Use a domain-specific delivery adapter only when unavoidable. The adapter becomes a
plaintext holder and must itself qualify. The target namespace, workloads, administrators,
backups and every reader capable of exposing the Secret enter the trust boundary. Verify
the release, scope, isolation, mount and actual workload adoption. A workload creator can
often obtain data without direct Secret read access. Kubernetes Secret encoding alone
gives no confidentiality.

Use a separate narrowly scoped provider identity for that workload, not a master
credential. Keep the provider revocation path independent. If the target cannot enforce
the holder set, block delivery. The [Kubernetes RBAC package](../kubernetes-rbac.md) does
not issue general Secret permissions to solve this problem.

## Recovery

A replacement computer starts from an independently trusted, current private checkout with
encrypted recovery material and the master password. Verify the checkout, trust anchors,
owner and exact version references, then unlock locally. Open each referenced recovery
record and verify its context in memory. Report only references and the checks completed.
Never print material or automatically create missing versions.

A previously trusted but stale snapshot can establish only which bytes were saved. It
cannot establish current selection, permission, absence of an issuance or permission to
reuse a name. Recovering bytes and resuming authority are different decisions. Restore
current approval evidence or reestablish trusted authority before releasing credentials.
Losing one ephemeral delivery identity requires a fresh request, not a new provider
credential. After loss of a custodian, verify a new assignment, establish new custody
under explicit authority and rotate exposed provider credentials. Retained provider
control, application backups and access to the private checkout are independent recovery
requirements. A password cannot restore an unavailable provider account.

## Acceptance checks

Use disposable, synthetic data and trusted test doubles. Never use actual credentials or
write sensitive values into diagnostics. Test cancellation and interruption after each
committed effect. No provider, cluster or external store is needed for routine tests.

| Scenario | Required observation |
|---|---|
| Submitted attempt closes while a publication is delayed | Exactly one conditional transition wins. A losing worker cannot revoke the selected credential |
| Custody change without provider rotation | No routine revocation of the active credential. An older version still opens with its own original recovery context |
| First enrollment, two concurrent writers | One immutable winner. The loser observes it and never overwrites the content |
| Previously active version missing from rebuilt inventory | Restore exact durable record or stop. No generation |
| Owner, reference, provider or delivery key changed | No release under the previous decision |
| Reader can fetch a sealed Key but lacks an opening handle | No usable credential |
| Custodian can open but recipient cannot receive | No publication |
| Caller may perform one edit or operation | Owner checks the operation. Caller never receives material |
| Fresh session after a process crash | New public recipient. Old delivery cannot be reused by the new process |
| Replayed response, different requester or replaced object | Reject mismatched publisher, version, request identity, session or context |
| Two release attempts, timeout after first write | Observe an existing valid response. No duplicate publication or new provider issuance |
| Incomplete evidence or delayed approval withdrawal | No fresh release on uncertainty. Treat in-flight publication as potential exposure |
| Recovery-only Key, custodian offline | Restart waits for trusted unlock. No fallback to a general operator |
| New candidate but old version selected | No automatic switch by name or age |
| Only some consumers have adopted the candidate | No routine retirement of the working version |
| Provider returns the new secret only once and a reply is lost | Discover and securely resolve that issuance or block |
| Delivery withdrawn, retained external session | Report remaining access until the provider confirms loss |
| Old Delivery removed and another Key wraps the same provider credential | Previous holders may still have the bytes. No enlargement of powers from incomplete holder history |
| Recipient receives provider scope exceeding its authority | Refuse disclosure. Require mediation or a narrower credential |
| Checkout and password only | Recover exact test bytes offline without a cluster. Policy recovery is separately verified |
| Wrong password, truncated envelope or missing record | No plaintext, new credential, partial restore or destructive cleanup |
| Converged second pass | No writes, repeated disclosure, generation or needless resealing |

Check that errors, panic handling, audit events, traces, metrics and resource diffs
contain no sensitive values. Log only stable references, evidence freshness, affected
operation and a safe reason. Redact even ciphertext in routine logs. Bound data lifetime
and avoid unnecessary copies. Garbage-collected process memory does not guarantee erasure.

## Implementation references

-
  [Credential brokering and injection](https://developer.hashicorp.com/boundary/docs/concepts/credential-management)
  illustrate why the party receiving a credential matters.
-
  [Google Secret Manager rotation](https://docs.cloud.google.com/secret-manager/docs/rotation-recommendations)
  and
  [AWS rotation checks](https://docs.aws.amazon.com/secretsmanager/latest/userguide/rotate-secrets_lambda-functions.html)
  motivate exact versions, verifying destinations and testing candidates before promotion.
-
  [Kubernetes Secret precautions](https://kubernetes.io/docs/concepts/security/secrets-good-practices/)
  cover indirect exposure through workloads.
  [Authentication caching](https://kubernetes.io/docs/reference/access-authn-authz/authentication/)
  is one reason to verify effective withdrawal.
- [Vault lease semantics](https://developer.hashicorp.com/vault/docs/concepts/lease)
  distinguish provider-enforced leases from ordinary stored values.
