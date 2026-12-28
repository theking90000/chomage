# Cryptography

**Design proposal.** To recover on a replacement computer, start with a checkout you trust
independently and enter your master password. The CLI opens the encrypted recovery
identity for this session. With it, you can recover the credentials you need from the
checkout. You don’t need a working cluster or any state from the old computer.

The password unlocks the identity. It can’t tell you whether the checkout is genuine or
whether someone has replaced a file with an older version. Establish which published
revision you trust before opening anything.

![The password can unlock either of two separate local records. The recovery identity opens sealed credentials. A different signing key approves a statement.](diagrams/cryptography.svg)

## Who does what

Cryptography is a library that runs inside the process using it. The CLI is one client.
There’s no cryptography server, controller or resource to declare.

- The caller chooses the intended recipients and supplies the expected identity.
- Cryptography seals and opens data, signs approvals and verifies signatures.

For example, [Credentials](credentials.md) supplies a purpose and a name.
`Recipients.SealNamed` and `Opener.OpenNamed` use the cryptographic scope
selected when preparing the recipients or opener. To prepare an opener
for a Credential, allow `NamedBinding(scope, credentials.Purpose, ref.Name)`.

## Seal and open

Chomage uses the Go [age][age] library and its native hybrid recipients. Anyone with a
recipient’s public identity can seal data for them. Opening it requires the corresponding
private identity.

Successfully opening a file tells you neither who produced it nor everyone else who can
open it. Rely on a trusted producer to seal it for the intended recipients and
independently authenticate the published version you use.

Password protection with age is reserved for local recovery secrets. One master password
can protect two separately encrypted files. One holds the recovery identity. The other
holds a local signing key if you need one. Recovering a credential leaves the signing key
locked. Anyone with both files and the password can use both keys.

## Sign and verify

For signed approvals, Chomage uses Ed25519 and [DSSE][dsse] to sign both the approval and
its type. Signing and opening use separate keys. A valid signature gives you no means to
decrypt a secret.

Suppose you sign a one-use confirmation to erase a particular disk during a recovery
session. Editing the disk identifier invalidates the signature. The original signature can
still verify in a later session. The owner of the operation must reject it when the
session changes.

If the owner can’t tell whether the disk’s contents are recoverable, it stops. A one-use
approval applies only to proven irreversible loss.

Before dispatching the erase, the owner checks expiration against a trusted clock,
rechecks the disk’s identity and current state and atomically claims the approval in
durable storage. A valid signature alone establishes neither freshness nor one-time use.
If the operation is interrupted, the owner observes the disk again. An uncertain result
never authorizes a second erase.

## Limit private operations

Unlocking a key makes a private operation possible. The operation still requires prior
authorization or independent recovery authority. Unlock only what that operation needs.
Access ends when the operation or authorized recovery session finishes or is cancelled.
Closing a handle doesn’t guarantee that every copy in memory has been erased.

Keep recovery material separate from unattended use. Supply each reader with
its own limited opening handle. Keep that handle in the process that uses it.

## Loss and rotation

Changing the master password rewraps the local recovery files. Their keys stay the same.
The old password can still open old copies.

Replacing an opening key requires sealing the affected secrets for the new identity.
Verify recovery with the new identity before retiring the old one. Replacing a signing key
requires updating the verification key trusted by each caller.

If a credential may have been exposed, revoke or replace it at the provider. Changing who
can open future copies won’t invalidate a credential someone already recovered.

Keep an independently trusted copy of the encrypted recovery material. If you lose the
password or the recovery identity and no other authorized recipient can open a secret,
Chomage can’t recover it. You’ll need another way to regain access at the provider.

See the [implementation guide](implementation/cryptography.md).

[age]: https://pkg.go.dev/filippo.io/age@v1.4.0
[dsse]: https://github.com/dsse-lf/dsse/blob/master/protocol.md
