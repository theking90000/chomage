# Cryptography

> **Scope.** This proposal assumes a particular recovery and signing arrangement.
> First identify [which actors need which operations](design/examples/infrastructure/identity.md)
> and [what has to survive](design/examples/infrastructure/data.md).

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

- [Credentials](credentials.md) chooses who can open each secret, who holds the private
  material and when to release it.
- [Authorization](authorization.md) checks authenticated evidence against the trusted
  authority, current time and intended effect supplied by the caller.
- Cryptography seals and opens data, signs approvals and verifies signatures.

The library doesn’t need to understand a package or a Key declaration. The owner of each
managed effect observes the target, applies the authorized change and verifies the result.

## Seal and open

Chomage uses the Go [age][age] library and its native hybrid recipients. Anyone with a
recipient’s public identity can seal data for them. Opening it requires the corresponding
private identity.

Successfully opening a file tells you neither who produced it nor everyone else who can
open it. Rely on a trusted producer to seal it for the intended recipients and
independently authenticate the published version you use.

The recipient creates a one-time identity locally before making the request and binds it
to that authenticated request. Publishing a response the recipient can decrypt already
discloses the secret. The sender checks authority before publishing. The recipient checks
that the response matches this exact request and session before using it.

Password protection with age is reserved for local recovery secrets. One master password
can protect two separately encrypted files. One holds the recovery identity. The other
holds a local signing key if you need one. Recovering a credential leaves the signing key
locked. Anyone with both files and the password can use both keys.

## Sign and verify

A protected authority can supply its current decisions directly. You can also choose a
signed profile to publish root grants or to issue separate one-use confirmations. If the
chosen source is unavailable, Chomage won’t switch to another. The same freshness and
enforcement checks apply either way.

For signed approvals, Chomage uses Ed25519 and [DSSE][dsse] to sign both the approval and
its type. Signing and opening use separate keys. A valid signature gives you no means to
decrypt a secret.

Suppose you sign a one-use confirmation to erase a particular disk during a recovery
session. Editing the disk identifier invalidates the signature. The original signature can
still verify in a later session, but Authorization rejects the confirmation because the
session has changed.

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

The master identity and password stay off the cluster. For unattended use, an isolated
online custodian holds a separate, limited key. Its private handle stays inside the
custodian and is never serialized into a reconciler’s environment. It depends on an
independent source to unlock its private material.

## Loss and rotation

Changing the master password rewraps the local recovery files. Their keys stay the same.
The old password can still open old copies.

Replacing an opening key requires sealing the affected secrets for the new identity.
Verify recovery with the new identity before retiring the old one. Replacing a signing key
requires updating which signatures Authorization trusts.

If a credential may have been exposed, revoke or replace it at the provider. Changing who
can open future copies won’t invalidate a credential someone already recovered.

Keep an independently trusted copy of the encrypted recovery material. If you lose the
password or the recovery identity and no other authorized recipient can open a secret,
Chomage can’t recover it. You’ll need another way to regain access at the provider.

See the [implementation guide](implementation/cryptography.md).

[age]: https://pkg.go.dev/filippo.io/age@v1.4.0
[dsse]: https://github.com/dsse-lf/dsse/blob/master/protocol.md
