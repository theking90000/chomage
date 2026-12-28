# What does “everything in one repository” promise?

[Design](../../README.md) / [Infrastructure example](README.md) / [Git publication](git.md)

The team wants one place to describe what should run. It also wants to
recover after losing the machines. Test those promises separately.

```text
       Accepted declarations ----> what the team wants
       Current observations -----> what exists now
       Independent material -----> what can survive the chosen loss
```

A sealed credential can be part of the accepted history and also part
of the recovery material. A database export can survive elsewhere.
A current prohibition can be maintained by an independent issuer. Each
fact needs an owner and a way to establish its meaning at the point of use.

## Remove everything except a trusted checkout

| Question | What the checkout can answer | What else may be needed |
|---|---|---|
| Which release was selected? | The recorded artifact identity and inputs | Evidence that the choice is still current, plus retrievable bytes |
| Which database should be bound? | The selected logical dataset | Existing data or a verified restore |
| Who was the intended holder of a token? | An approved, protected recipient binding if included | Evidence of who can still act as that holder |
| Can the replacement obtain the token? | A sealed version or a reference to its custodian | An independent opening capability or a surviving custodian and valid access |
| May this disk be erased? | At most the recorded request or earlier decision | Current identity, conditions and independent evidence about prior use |
| Was the service healthy yesterday? | Only independently trustworthy history deliberately recorded there | Evidence from the service or its observers |

## A stronger requirement has a cost

Suppose the operator requires every long-lived credential to be recoverable
without the original issuer's storage. A reference alone cannot satisfy
that requirement. An [encrypted declaration](credentials.md) might, if
the material is exportable and the opening capability survives. If a
provider permits only reissuance, test whether restoring equivalent access
is acceptable.

Conversely, saving an obsolete provider token does not oblige the provider
to accept it. The team needs an independent way to recover the account
when that is part of the failure it wants to survive.

## What should flow back?

A [generated credential](credential-publication.md) can enter history if
an authorized producer is responsible for making that selection durable.
An observed change in a running workload is evidence for its owner to
compare. Writing every observed difference back into desired state would
let an accidental edit silently choose the next release.
