# A decision about one irreversible change

[Design](../../README.md) / [Infrastructure example](README.md) / Confirmation

A declaration can outlive every machine it references. Treating a permanent
declaration as permission to erase any future disk with a matching name
would make recovery dangerous.

The effect owner assesses the consequences and enforces the preconditions.
The operator or another independently approved authority decides about the
specific loss. The mechanism carrying that decision remains open.

```text
  Desired installation                   Actual machine
           |                                    |
           +--------------+---------------------+
                          v
             Owner identifies the difference
                          |
           +--------------+---------------+
           |                              |
      Already satisfied          Exact destructive change
           |                              |
    Verify and stop              Establish recoverability
                                          |
                                 Independent confirmation
                                          |
                                 Recheck and claim once
                                          |
                                 Act, then observe again
```

## What must remain bound together?

Identify the original request, actual executor, machine and disk, observed
starting state, intended image, affected data, required recovery evidence
and validity limits. A name or an editable summary is insufficient. A
material change invalidates the decision. Never include a secret in the
review.

A verified backup can make data recoverable. The exact disk erase still
requires explicit approval. When recoverability is unknown, stop. A
confirmation cannot turn an unknown target into an identified one.

## The dangerous interval

| Interruption | What a fresh execution can establish |
|---|---|
| Before review | Observe the target again. No destructive authority was conveyed. |
| After approval, before claiming it | Recheck the exact plan, current authority and whether the decision remains valid for this execution. |
| After the claim, before a known result | Dispatch may have occurred. Treat the approval as spent. Reobserve the target independently. |
| After the target changed, before reporting success | Verify the new state. An existing match requires no new approval and no write. |
| The record of previous use is unavailable | Preserve the machine. Reconstruct trustworthy evidence before any further destructive action. |

The claim must exclude concurrent dispatchers and survive process loss,
API reconstruction and rollback of ordinary declarations. A spent claim
proves use of the permission. It does not prove execution or success.
Abandoning a spent decision can require another review even when no
destructive write occurred.

The [lost reply example](../../composition/repetition.md) separates
permission to attempt an action from evidence that the effect took place.
Try [two simultaneous replacements](../../composition/claim.md) and
[restoring an older decision](history.md).

**Open.** Establish who can confirm an exact effect, how the owner verifies
freshness and what can prevent a second dispatch across independent
executions. Until those answers are demonstrated, automated observation
and safe corrections can proceed independently. Destructive dispatch
remains blocked.

See [withdrawal](withdrawal.md) for removal and [the enrollment
question](../../../talos-enrollment.md#what-does-when-authorized-mean) for SSH.
