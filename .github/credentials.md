# Credentials

> **Scope.** This proposal includes an online delivery exchange. Compare
> [direct recipients and external custody](design/examples/infrastructure/custody.md)
> before depending on that exchange.

**Design proposal.** Credentials keeps secrets recoverable and delivers them to approved
holders. Any domain can own a credential. The owner decides which provider identity it
represents, which version to use and how to verify that it works.

## What access means

Reading an encrypted Key gives you the ciphertext. Receiving a usable credential can give
you access to the external system. Anyone who receives [bearer tokens][bearer] can
exercise all the privileges the provider grants those tokens, even outside Chomage. A
Chomage permission cannot narrow those privileges once the recipient has the token.

If a caller needs only one operation, let the package that understands it perform it. For
example, the Editor can validate and publish an authorized change to Git. The caller never
needs the Git writer credential.

[Authorization](authorization.md) checks who may receive a particular version and who may
open it. Cryptography seals material to selected identities and opens it for them. A
signed approval supplies no decryption key. Standing approval cannot grant permissions at
the provider. Trusting a Registry gives its packages no general access to credentials.

A standing approval can authorize automatic delivery. It defines which holders and
versions qualify. Check both at each release. A package installed later qualifies only if
it meets the same conditions.

![A custodian releases the credential to the verified Editor. A caller requests an edit without receiving the credential. The provider controls actual repository access.](diagrams/credentials.svg)

## Keep one Key per version

A Key holds one immutable version of a credential. Give each version a new name and never
reuse it.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Key
metadata:
  name: git-writer-1
spec:
  owner: editor/writer
  sealed: <sealed recovery material>
```

`owner` identifies the durable owner and purpose. Credentials treats `editor/writer` as an
opaque name. The Editor defines what belongs there and selects `git-writer-1` explicitly.
Creating another Key for the same purpose leaves that selection unchanged.

A trusted process generates or imports the credential and seals it before storage. The
first importer or verifier must already be trusted for the credential’s full possible
scope. Seal every version for recovery.

With prior approval, also seal it to an isolated online custodian whose authority is
limited to the versions it needs. Before giving anyone else access, including an online
custodian, verify that the actual provider identity and all effective privileges fall
within that holder’s authority.

Provision a first version only on explicit request or under prior approval that covers its
creation. Make it durable in the trusted private checkout before relying on it. Missing
runtime state never justifies generating a replacement.

Some providers activate a credential before revealing it just once. If an issuance reply
is lost, check whether another producer committed the result or the provider can return it
again. Before abandoning the attempt, prevent late publication. Revoke the exact
credential only after verifying that no producer committed it and nobody uses, shares or
depends on it. If you cannot verify the outcome, stop.

Keep plaintext out of declarations, status, logs, command arguments and incidental runtime
files.

## Deliver to a running process

When the recipient runs in a separate process, it requests a short-lived Delivery through
Resources. `spec.key` identifies the exact Key and `spec.recipientKey` holds the
recipient’s verified public delivery key. Resources supplies the authenticated caller’s
identity. The caller cannot choose an identity in the request.

```yaml
spec:
  key: git-writer-1
  recipientKey: <verified public key>
status:
  sealed: <response encrypted for this recipient>
```

Before each release, verify that the delivery key belongs to the authenticated recipient,
that the recipient may still receive this version and that the custodian may still open
it. If the custodian lacks the necessary material or any check is uncertain, leave the
request unfulfilled and report what is missing.

Only the approved custodian can write `status.sealed`. The recipient verifies that the
approved custodian produced the response and opens it locally. A replacement process must
make a fresh request.

**Publishing a response the recipient can decrypt discloses the credential, even without acknowledgement.**
Stopping delivery or encrypting the credential again cannot recall earlier copies.

Some workloads require a Kubernetes Secret. The adapter that writes it and everyone who
can read it or cause a workload to expose it become effective holders. Verify their
authority before creating the Secret.

## Give the Editor a Git writer

The Editor package declares its need for a Git writer. Selecting the Editor brings that
requirement into the installation. A distribution without the Editor has no reason to
provision or unlock a writer.

Import the first writer through a trusted local edit that can publish to the private
checkout independently of the Editor. Approve delivery to the verified Editor identity
alone. The operator can observe whether the dependency is ready without receiving the
writer. Anyone who can replace the code running as the approved Editor could still read
the credential. Keep trust decisions, writer approvals, recipient assignments and approved
Editor code beyond the Git writer’s control.

The online custodian uses an independently provisioned key handle. It can deliver the
writer after an Editor restart without relying on Credentials to unlock itself.

- If the online custodian is available, the Editor can receive its writer automatically.
- If the custodian’s key handle is locked, unlock it locally.
- If the online identity is lost, authorize a replacement and seal a new Key version from
  the trusted recovery copy. Rotate the provider credential if exposure is possible.

If the Key is sealed only for recovery, a fresh start requires another trusted unlock.
Verify the recipient and its authority, then open the Key locally and seal the credential
directly to the recipient’s verified public key. Keep the master identity and password
outside the cluster.

## Rotate, withdraw and recover

During rotation, the owning domain records the current, candidate and retiring versions
durably by name. Never infer the selection from creation order. Preserve rollback while
the provider allows overlap. If only one credential can be active, require a preapproved
cutover with a recovery plan. Check authority before delivery and verify actual provider
access before reporting success.

After an interruption, read the current selection, consumer state and provider state
again. If the evidence is incomplete, preserve both versions and report what remains
unknown.

Changing who can open an envelope can leave the provider credential unchanged. Check
whether another Key still depends on it before revocation. To isolate holders, rotate the
underlying credential.

Anyone who kept a copy also gains any new privileges granted to that credential. Missing
Delivery records do not prove those copies are gone. Use a separate credential unless
every past holder is authorized for the new privileges.

Withdrawing one delivery path leaves others open. A response already in flight may still
reach its recipient. Check every path and verify that the provider rejects the credential
and has ended any remaining sessions. Irreversibly destroying recovery material requires a
separate explicit decision. Neither withdrawal nor a failed read authorizes destruction.

On a replacement computer, use an independently trusted private checkout and the master
password to recover the selected versions and their ownership and custody bindings.
Recovering encrypted material proves neither that the provider still accepts the
credential nor that the approval is current. Recovering application data requires its own
backups.

See the [implementation guide](implementation/credentials.md) for the reconciliation and
verification steps.

[bearer]: https://datatracker.ietf.org/doc/html/rfc6750#section-1.2
