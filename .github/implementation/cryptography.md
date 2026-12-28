# Implement Cryptography as a local library

> **Scope.** This guide assumes particular holders, keys and private operations.
> A [change of custody](../design/examples/infrastructure/custody.md)
> requires reviewing those assumptions.

Read the [design](../cryptography.md),
[Credentials contract](credentials.md#seal-and-deliver) and
[Authorization design](../authorization.md). The acceptance case is a clean replacement
computer. An operator with an independently authenticated checkout and the right password
can recover selected sealed material without a cluster or previous workstation. The same
operator can verify approvals without opening private material.

## Decision and scope

Build a small Go library. It has
**no reconciler, CRD, private key server, filesystem layout, network listener or dependency on Base**.
A public key, a local handle and a signed document need no separate lifecycle controller.
Their owners reconcile the effects. Do not send private operations to a shared signing or
decryption service.

| Caller | Chooses and verifies | Library responsibility |
|---|---|---|
| Trusted local client | Which protected record and operation the operator authorized | Create or unlock only the selected private identity |
| Credentials owner | Version, recipient set, custody, context, publisher and permission to disclose | Seal bytes or open them with the designated identity |
| Recipient | Exclusive session identity and verified response context | Generate a local recipient and open one delivery |
| Approval issuer | Exact reviewed decision bytes and purpose | Sign a typed statement with a separate signing identity |
| Authorization verifier | Independently pinned signer, expected type and current trust | Verify the signature and return the exact signed bytes |

No API endpoint accepts arbitrary content for signing or opening. The caller must enforce
current authority before a private operation and before dispatching its result. The
library enforces handle type, identity, scope, lifetime and data integrity. Do not import
Authorization from Cryptography. The signed source needs public verification to establish
its first decision.

### Dependencies

- Use [filippo.io/age v1.4.0](https://pkg.go.dev/filippo.io/age@v1.4.0) directly. Use
  native hybrid recipients for all new opening identities. Use its scrypt recipient only
  for password-protected local recovery records. Keep binary age v1 on the inside. No
  shell process, SSH-agent bridge, plug-in or implicit identity lookup.
- Use Go [crypto/ed25519](https://pkg.go.dev/crypto/ed25519) and
  [DSSE v0.11.1](https://pkg.go.dev/github.com/secure-systems-lab/go-securesystemslib/dsse)
  from `github.com/secure-systems-lab/go-securesystemslib`. Use the library’s typed
  envelope implementation. Do not implement signing, pre-authentication encoding or
  encryption primitives.
- Use the repository toolchain. Pin the chosen modules and sums when implementing.

## Public operations

These are semantic signatures. Use ordinary Go types, context cancellation and errors.
Keep the API small. Do not expose private key strings or a polymorphic key that can both
sign and decrypt.

| Operation | Inputs | Successful result |
|---|---|---|
| New session | Trusted purpose, scope, known binding values and lifetime | Pending local opener and canonical public recipient |
| Bind session | Pending handle plus validated complete context | The same handle bound once to that context |
| Load opener | Trusted loader, current assignment, scope, permitted operation and pinned recipient | Restricted local opening handle |
| Provision local record | Role, trust scope, password supplied locally and approval to create | New encrypted local record and public pin. No exported plaintext secret |
| With unlocked record | Trusted expected role, scope, pin, encrypted record, local password, frozen permitted use and bounded callback | Result of that callback only |
| Rewrap | Authenticated original password record, expected role, scope, pin and local old and new passwords | New verified encrypted record for exactly the same identity. No exported key |
| Seal | Exact expected context, bounded bytes and verified recipients | Complete binary age ciphertext |
| Open | Compatible active opener, expected context and ciphertext | Verified bytes for a bounded local use |
| Sign | Active signer, approved payload type and reviewed bytes | DSSE envelope |
| Verify | Trusted public key, required type and untrusted envelope | Verified body bytes |
| Close | Local handle | Idempotent end of access |

All request publication, source verification and policy checks below are caller
responsibilities. The library sees only the chosen purpose, context, keys, data and local
lifetime. It has no Resources client. A fresh session opener never needs a password
record. Provisioning a persistent identity is a separately authorized operation. It is
never a fallback for failed unlock.

**Session creation.** Generate the local recipient first. The pending handle cannot
decrypt. Its scope, selected version, authenticated principal, intended releaser and
deadline are already fixed. Submit the public recipient through Resources. Only after a
trusted read confirms the exact request, including its assigned object identity, may the
caller bind the pending handle to that request. Resolve a lost reply using the same
immutable name and inputs. Deny rebinding, including after same-name replacement.
Abandonment requires closing this handle and starting a fresh request.

**Online restart.** The independently secured loader supplies the existing native private
identity in process to the trusted loading function. Parse there, check the exact
independently pinned public recipient, immutable custody assignment, allowed scope and
lifetime, then discard the temporary input. A remote handle that cannot perform the
selected native opening operation is unsupported. Invalidate the handle on reassignment,
expiry, cancellation, shutdown or loss of trust. If no compatible loader is available,
wait for a trusted activation. Never substitute a more powerful identity.

### Handle rules

Freeze every use restriction before entering the callback. Copy slices, maps and byte
buffers. For signing, admit only the single reviewed type and exact bytes once. For
recovery, admit only the preselected set of purpose and context pairs. A general caller
cannot set or widen these restrictions on first use. The trusted local owner supplies the
reviewed inputs.

An opaque handle owns one role, one pinned public identity and one bounded use context. No
exported private fields, getters, generic signing interface, default serialization, text
conversion or diagnostic representation containing material. Deliberately reject
marshaling. A copy of an exported wrapper cannot extend a closed handle’s lifetime.

- The trusted client supplies cancellation and the scope of work. Check them before
  expensive steps, after completion and before presenting a result. A cancelled operation
  returns no usable result. Never pass a private handle through a reconciler environment
  or independent process boundary.
- Obtain authority for the exact operation or an independently approved recovery set
  before activation. Unlocking is not authorization. Bind the handle to that scope,
  purpose, exact reviewed operation or recovery set, expiry and cancellation. Recheck the
  supplied context on every use. Confine the signer to the already reviewed type and bytes
  for that callback. Never keep it for subsequent reconciliation rounds. Closing
  invalidates every wrapper over that handle. Stop new work and coordinate any outstanding
  use before returning from close.
- A designated online custodian can retain its separate opening authority while its
  protected assignment is valid. An individual open still requires the exact authorization
  for that record. Its ability to open previous copies continues wherever its private key
  is retained.
- Keep the session recipient only until its Delivery is consumed, abandoned or expired. A
  process restart creates a different recipient and requires a fresh Delivery. Persisting
  a private session key would silently change this guarantee.
- Prefer short-lived buffers and minimal copies. Best-effort clearing cannot prove memory
  erasure, especially for strings, garbage-collected values and library copies. Anyone
  controlling the process or its memory can use the identities available to it.

## Identity records

### Recovery and delivery openers

Use `age.GenerateHybridIdentity`. Obtain its public recipient through
`Recipient().String()`. Parse each public identity separately with
`age.ParseHybridRecipient`. Require a byte-for-byte round trip through `String()`. Reject
whitespace, alternate encodings, private identities, multiple keys in one field and
duplicate recipients. Enforce the caller’s exact approved recipient set before encryption.

Use `age.ParseHybridIdentity` only inside a trusted local private-record loader. Verify
the derived public recipient against the independently selected pin before use. A matching
name is insufficient. Neither the file being opened nor an incoming delivery chooses its
own trusted pin.

### Approval signers

Use `ed25519.GenerateKey` with the standard secure randomness source. Store only the
32-byte seed inside the encrypted signing record. On unlock, require `ed25519.SeedSize`,
then use `ed25519.NewKeyFromSeed`. Derive the public key and compare it with the expected
pin. Never construct an expanded signing key by appending caller-supplied public bytes.

Use the 32-byte public key, encoded in padded standard base64, as the public signing pin.
Always validate exact lengths using `PublicKeySize`, `PrivateKeySize`, `SeedSize` and
`SignatureSize` as applicable **before** calling APIs with length preconditions. Identity
creation and role assignment occur independently of the payload being approved.

### Password protection

Use two distinct records if local signing is selected. The recovery opener is never the
signing key. Generate them independently. The same master password can protect both, so a
holder of that password and both records ultimately controls both roles.

| Local purpose | Context keys | Private data inside the password envelope |
|---|---|---|
| `recovery-opener/v1` | `scope`, `pin` | The single native age identity encoding, no newline |
| `approval-signer/v1` | `scope`, `pin` | The exact Ed25519 seed |

The password comes from a trusted local input channel. No default, trimming, Unicode
normalization, command argument, process environment, serialized parameter or saved
password. Reject an empty password and require a strong unique recovery password. Keep the
CLI responsible for interactive input. The library never prompts, retries on its own or
logs the password.

Use `age.NewScryptRecipient` as the **only** recipient for each password envelope. Set
`SetWorkFactor(18)` before encryption. Use `age.NewScryptIdentity` and
`SetMaxWorkFactor(18)` before opening this profile. The latter is a ceiling. It does not
configure a minimum. Accept local records only from the verified provisioning path. Do not
build a password oracle for arbitrary uploaded files.

Budget about 256 MiB of working memory for this
[age implementation](https://github.com/FiloSottile/age/blob/v1.4.0/scrypt.go) at this
setting, plus runtime overhead. Serialize password processing. A context cannot forcibly
interrupt the library’s password derivation. Check cancellation again before use and
discard a late result. If the host lacks capacity, stop and use a suitable trusted
recovery host. Never retry with lower settings.

The client records encrypted artifacts, exact roles, scope, public pins and independently
verified versions through the authorized publication path. The library creates no
temporary files. Test a new record by opening it and checking the derived identity before
any dependent credential or approval relies on it. Rewrap uses the same internal opening
and validation path. It can only encrypt the identical record under a newly supplied
password. Never use rewrap to change the role, scope, identity or pin. A missing,
conflicting, corrupt or inaccessible artifact must never trigger automatic replacement.

## Encrypted content

Use [age v1](https://age-encryption.org/v1) as the encryption format. A small versioned
JSON object **inside** the encrypted file carries the application’s expected context. It
has no cryptographic logic of its own.

| Field in order | Representation |
|---|---|
| `version` | Integer 1 |
| `purpose` | Exact purpose selected by the local caller |
| `context` | Map of required nonempty string keys to nonempty string values |
| `data` | The byte string, encoded by Go as padded standard base64 |

Serialize the fixed-field structure with `encoding/json.Marshal` and no final newline.
Accept the identical encoding on read. Reject invalid UTF-8 before parsing, unexpected or
missing fields, duplicate keys, alternate casing, trailing input and unknown versions.
Require exact typed decoding followed by a byte-identical re-encoding. Context strings are
opaque. Do not normalize paths, case, Unicode or aliases. Validate byte fields by bounded
decoding and comparing their canonical encoding to the original string.
[Strict base64](https://pkg.go.dev/encoding/base64#Encoding.Strict) alone still ignores
newlines.

The following framing fixture contains only the public three-byte string `abc`. It is an
encoding test and has no authority.

```json
{"version":1,"purpose":"fixture/v1","context":{"scope":"test"},"data":"YWJj"}
```

The library checks purpose and context against independently derived expectations. Its
callers own their schemas. Do not dynamically recognize providers, release types or
resource kind names inside the library.

### Credentials interoperability

These are the exact inputs the Credentials adapter supplies. They are required in full. An
extra field is a context mismatch.

| Purpose | Context keys | Allowed recipients |
|---|---|---|
| `credential-key/v1` | `scope`, `owner`, `key`, `custody` | Verified recovery recipient and optionally one specifically approved online custodian |
| `credential-delivery/v1` | `scope`, `owner`, `key`, `request`, `principal`, `recipientKey`, `releaser` | Exactly one session public recipient |

- The durable custody plan reference `custody` identifies the original set of approved
  recipients. Keep it with the trusted version history. Recovering a previous version
  requires its own context.
- `request` identifies the exact authenticated request instance. `principal` identifies
  its verified recipient. `recipientKey` is the canonical public recipient generated for
  that session. `releaser` identifies the single trusted producer of the response.
- Construct the context from protected inputs. Never let the ciphertext, an
  unauthenticated caller or a package declaration specify what a successful match should
  be. Check permission for the operation independently of the match.
- Encode the **finished binary file** once as padded standard base64 in `Key.spec.sealed`
  or `Delivery.status.sealed`. A plaintext field never crosses Resources. Do not use a
  textual armoring layer or a second credential format.
- Seal the delivery for that session only. Never copy the recovery envelope into a
  Delivery or include a recovery or operator recipient on the delivered copy.

Native age encryption authenticates the encrypted contents under the file key. Anyone
knowing a public recipient can create a ciphertext. A recipient cannot determine every
other recipient by successfully opening a file. The designated producer enforces the list
when sealing. Authenticate its publication under the correct identity and immutable input
references. Verify the committed encrypted bytes against the trusted record. Reject a
replacement ciphertext from an unverified source even if it opens successfully.

### Limits and processing order

| Quantity | Upper bound |
|---|---:|
| Canonical public recipient string | 8 KiB |
| Encoded context map | 16 KiB |
| Purpose | 128 ASCII bytes |
| Secret or private data before encoding | 64 KiB |
| Complete encoded inner object | 128 KiB |
| Complete binary encrypted file | 256 KiB |
| Exact signed decision body | 256 KiB |
| Serialized DSSE envelope | 384 KiB |

Reject empty material, unknown types and oversize inputs. Apply bounds before allocation,
to encoded and decoded values, and while reading. Use the smaller of the library and
calling domain bounds. Do not buffer an unbounded request just to check its size.

**Seal**

1. Resolve the intended context, recipients and permission. Match recipient count, exact
   public pins and role. Fail on any unapproved recipient. Construct the bounded content.
2. Start `age.Encrypt` on a bounded in-memory destination. Check every write and the
   [required final Close](https://pkg.go.dev/filippo.io/age@v1.4.0#Encrypt). Never publish
   partial bytes.
3. Recheck context cancellation and current authority before returning material for
   publication. Only the owner commits it. Randomized ciphertext is never the comparison
   key for reconciliation. Reuse an existing verified record.

**Open**

1. Verify independently protected origin, byte limits, expected scope and current
   authority. Select exactly one appropriate local handle. Do not try a collection of
   unrelated identities.
2. Call `age.Decrypt`, then read the returned stream through authenticated EOF into a
   private, bounded buffer. Read up to the inner size limit plus one byte. Reject overflow
   or any error. Do not return or act on a valid prefix.
3. Decode the entire inner object. Require the exact purpose, expected context and data
   bounds. For private records also verify the derived public identity. Abort on
   cancellation or loss of the authorized operation.
4. Only now let the intended local consumer use the result. Never stream unchecked
   plaintext to a provider, status writer, importer or public output.

### Which permission protects an opening

For a custodian opening a Key to fulfill a Delivery, use the action
`cryptography.chomage.dev/v1/open` with exact target `{scope, handle, purpose, record}`.
The handle is an independently assigned opaque reference bound to one pinned public
identity. The purpose is `credential-key/v1`. The record is the immutable Key name in that
scope. Bind the protected Key, owner and custody assignment to the same decision. Do not
accept the requested handle solely from the client.

Check permission for the designated opener and the intended recipient independently before
opening and again before publication or local handoff. This also applies if one process
both opens and receives the material. Local opening of a session response by its recipient
does not convey permission to open a recovery record. Explicit offline recovery relies on
the operator’s independent recovery authority and never implies permission to make a new
remote disclosure.

## Signatures

Use this adapter only for inputs whose independently configured source requires
signatures. Root publication and one-use confirmation may choose different sources. The
[direct source](authorization.md#authenticate-the-two-inputs) needs no signer, DSSE
envelope or signature verification. It requires authenticated publisher provenance and
equivalent freshness checks. Never infer the source from incoming bytes or retry a
rejected signature as direct input.

Use [DSSE v1](https://github.com/dsse-lf/dsse/blob/master/protocol.md) envelopes over
**exact bytes** from the reviewing owner. The supported signing profile is one pinned
Ed25519 signer per envelope. No key discovery, certificate chain processing or threshold
policy is required.

| Decision | Required authenticated payload type |
|---|---|
| Current root grants | `application/vnd.chomage.approval-set.v1+json` |
| One-use authorization | `application/vnd.chomage.confirmation.v1+json` |

The [Authorization adapter](authorization.md#root-authority) owns the meaning of the body
and its acceptance rules. Keep this table at the signing and verification call sites. The
library treats the approved type and bytes as opaque. Never take the expected type or
issuer identity from the received envelope.

1. At trusted review time, validate the entire typed decision and freeze its bytes.
   Present exactly that decision to the operator. Reject changes after review. A daemon
   cannot send arbitrary bytes for the local client to sign.
2. Use `dsse.NewEnvelopeSigner` and `SignPayload`. Adapt the local signing key to the DSSE
   signer interface using standard Ed25519 signing over the provided bytes. The library
   constructs its own pre-authentication encoding. Do not add a separate hash, context or
   serialization pass.
3. Use DSSE’s `Envelope` fields `payloadType`, `payload` and `signatures`. Require exactly
   one signature with `keyid` and `sig`. Use `dsse.SHA256KeyID` on the public key for the
   hint. The hint is **not authenticated** and cannot establish trust. Accept only the
   expected hint and verify under the independently selected pin.
4. Compare `payloadType` byte-for-byte to the required type on the same immutable
   envelope. `VerifyAndDecode` receives no expected-type argument. Reject unknown or
   duplicate envelope fields, malformed types, multiple signatures, noncanonical base64
   and excessive lengths. For DSSE payloads and signatures, write padded standard base64
   and accept both padded standard and padded URL-safe forms with exact re-encoding. This
   exception does not apply to stored ciphertext. Require a signature of
   `ed25519.SignatureSize` decoded bytes. Use `dsse.NewEnvelopeVerifier` with exactly the
   selected public verifier. Its `Public` and `KeyID` methods refer to the same pin. Its
   `Verify` method uses `ed25519.Verify`.
5. Require `VerifyAndDecode` to succeed with one accepted key. Pass
   **only the returned body bytes** to the correct typed decoder. Require an exact schema
   and the same scope, authority and decision the caller expected. Do not let a second
   parser reinterpret unsigned outer fields.
6. Before accepting a current approval, independently check the protected head revision.
   For one-use confirmation, match the exact action, target, revision, executor, session,
   validity and preconditions. The owner atomically claims the signed one-use identity in
   durable protected state before dispatch. Never key the claim by the outer encoding.
   Reverification cannot authorize reuse after a restart.

A verification key is public. It does not enable signing or opening. Conversely, someone
with the signing key can issue statements as that signer. Protect its control and scope
separately from custody. No delivery recipient or online custodian automatically receives
signing authority.

## Recovery, changes and interruption

Treat the private checkout as the independently trusted publication. Store no progress
journal there. Work on a reviewed snapshot. Explicitly protect the reference to the
current authority against rollback. A successful old decryption can support local recovery
of those bytes. It is not evidence that the version, approval or signer is still active.

| Desired change | Procedure | Required verification |
|---|---|---|
| First identity | Generate a distinct identity only for the chosen role. Produce its encrypted record and public pin. Commit both conditionally | Read the published bytes, unlock in a fresh process and verify the pin before use |
| Password change | Rewrap every identity required by the retained recovery set, including historical openers. Publish all new wrappers conditionally | Verify every new wrapper and unchanged public pin before switching. Old snapshots remain readable with the old password |
| New recovery opener | Generate and test the new recovery identity under independent authority. Establish new immutable sealed versions for retained credentials | Verify each new version and preserve access to historical records or retire them explicitly under separate authority |
| Online custody change | Requalify the replacement holder. Reopen under trusted recovery and create a new Key version with its approved recipients | Confirm the new path works. Old recipients may retain access to previous copies |
| Signing key rotation | Establish the replacement pin through an independently trusted authority change. Publish current approvals for the new signer | Verify current head and signatures under the replacement. Previously trusted signatures cannot reactivate prior policy |
| Suspected exposure | Stop affected use, isolate the holder and reestablish trust independently | Rotate exposed provider credentials, revoke authorizations and verify remaining holders and sessions separately |

Never promote a new signing pin merely because the same untrusted object contains a
signature under that pin. The protected association between scope and active signer must
be supplied independently. If the only known signing authority may be compromised, require
independent reestablishment before resuming activity.

The editor or owner reconciles durable records and their references. After an interrupted
publication, read the authoritative revision before deciding whether work remains.
Competing first issuers cannot replace the winning identity. Never automatically
regenerate missing private records. Keep any necessary older password wrappers or signed
historical context separately recoverable in the trusted backup.

### Error and disclosure rules

- A known locked handle, a prohibited purpose or a missing prerequisite that requires
  intervention gives the caller a reason to report `Blocked`. When fresh authority or
  origin cannot be determined, withhold use and report `Unknown`. Cancellation and
  operational failure are errors.
- Return a generic failure on malformed records, failed unlock, failed authentication or
  context mismatch. Internal classifications must not forward library messages that
  contain input bytes. Avoid exposing a password-checking service.
- Preserve neither raw data, seeds, passwords, private identities, envelopes nor bearer
  tokens in logs, examples, snapshots, diagnostics, telemetry or crash reports. A role, an
  opaque public reference and a sanitized reason suffice. The owner may durably publish
  only the intended encrypted records, public pins and reviewed signed statements. Keep
  them out of telemetry.
- The API must not return success together with an error or partial output. Close handles
  even on failure. Refuse use after closure. Cancellation cannot undo an operation or
  publication that already happened. Reobserve first.

## Acceptance checks

Use disposable material generated at test time. Test the public library boundary using the
pinned packages. No master keys, test passwords or private encodings belong in fixtures.

| Scenario | Expected result |
|---|---|
| Direct source for roots and confirmations | Check protected decisions without a signing key. Never accept unsigned input on a signed route |
| Only recovery material present | Recover selected records offline without ever loading the signer |
| Signing file unlocked alone | A typed statement can be signed. No recovery opener becomes accessible |
| Two independently generated roles | Distinct public pins and role-specific handle capabilities |
| Recovery plus one designated custodian | Each can independently open that version. A separate recipient cannot |
| Session response and a restarted consumer | Only the original session identity opens its envelope. A new process requests a new one |
| Delivery creation reply lost | Bind only after re-reading the exact request. Never rebind to a different object or new session |
| Caller mutates its original input after review | No change to a frozen statement, pin or context |
| Custodian restarts with a missing loader or mismatched pin | Block opening without switching to recovery authority |
| Same plaintext sealed twice | Both open. Reconciliation preserves the first committed record |
| Valid encryption from an unauthenticated producer | Refuse custody or release based on missing publisher evidence |
| Incorrect owner, purpose, scope, request identity or version | No bytes released |
| Content just below, at and above each limit | Defined bounds, no partial output. Include a truncated final chunk after 64 KiB |
| Malformed base64, extra context member or duplicated field | Reject without passing material to the consumer |
| Correct, incorrect and changed local passwords | Recover only the intended record. Old copies retain their original protection |
| Password change interrupted at publication | Inspect the independently trusted winning version. No mixed replacement |
| Same signature verified twice | Both checks can succeed cryptographically. Only one successful claim can authorize the effect |
| Correctly signed historical approval | Signature verification can succeed. Authority rejects stale scope or revision |
| Unexpected signer, altered body or valid signature under a different payload type | No verified decision |
| Two operations competing for the last permitted use | One authorized dispatch at most. Closure and cancellation release no late plaintext |
| Inaccessible session or custodian after restart | Known lock reported. No operator fallback or replacement of durable keys |

Run a cold-process exercise with only the trusted checkout and operator input. Assert byte
equality in memory and public outcomes without printing material. Exercise the binary age
format in both directions with another compatible reader. Test DSSE round trips using the
official verifier and confirm the exact returned bytes reach the decision parser.
Distinguish cryptographic verification from an end-to-end authorization or recovery test.
