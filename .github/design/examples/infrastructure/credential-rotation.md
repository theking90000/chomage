# Change who can use a credential

[Design](../../README.md) / [Infrastructure example](README.md) / Rotation and withdrawal

Changing a password that protects a recovery key, changing who can open
a sealed record and revoking a provider token have different effects.
Describe the outcome before choosing the operation.

```text
  Private opening key --> Sealed version --> Provider token --> Live session
         |                     |                  |                 |
   holder can open       holder can copy    provider accepts    may still work
```

| Change | Evidence of the intended result | Residual risk |
|---|---|---|
| Change the password protecting the same private key | A replacement session can unlock the new copy | The old password can still unlock old copies. |
| Seal material for an additional recipient | The verified holder can open the selected record | The holder now has the full power of the disclosed material. |
| Remove a recipient from future versions | Future protected publications exclude it | It may retain old ciphertext, plaintext or sessions. |
| Replace a provider credential | Consumers use the replacement and the provider rejects the retired credential | Sessions or other access paths may survive. Check them separately. |

## A rotation with overlap

The DNS provider allows two tokens at once. The durable source identifies
the currently selected version and the proposed replacement. Keep the
old credential recoverable while validating the new one. The new record
must already be durable and available to the intended holder before a
consumer can rely on it.

```text
  Selected v1, provider accepts v1         Normal operation
  Selected v1, provider accepts v1 + v2    Verify candidate v2
  Selected v2, provider accepts v1 + v2    Observe adoption by all consumers
  Selected v2, provider accepts v2         Verify v1 rejection and sessions
```

These rows describe observable combinations. A fresh process compares
the current selection, consumer behavior and provider state. It must not
advance on the strength of the row it last reported.

If the selected version is missing, preserve recoverable access and report
the mismatch. A previous token still working does not authorize an automatic
fallback. Never retire an old credential solely because new ciphertext
exists. If overlap is impossible, require an independently reviewed cutover
and recovery path before invalidating working access.

## Revoking a holder

Assume a recipient could retain what it received. Rewriting encrypted
history, deleting a response or denying future access cannot prove the old
provider credential is unusable. When exposure matters, the provider owner
must invalidate the affected access. Keep recovery copies according to
their separate retention policy. Irreversible destruction requires
[explicit confirmation](confirmation.md).
