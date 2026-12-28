# What the design exercises establish

[Design](../README.md) / [Examples](README.md) / [Feasibility](assessment.md)

An operator can reject an arrangement before deploying it if one allowed
sequence violates a required promise. A successful sequence establishes
much less. Other timings, failures and real provider behavior can still
change the answer.

```text
     Required promise       Reader can use every returned address
     Allowed sequence       Read A, switch to B, remove A, use A
     Observed consequence   The reader lost a promised copy
     Design question        Who keeps A available through its last use?
```

## Results worth checking

| Claim to challenge | Result under the linked assumptions | Consequence for this team |
|---|---|---|
| One owner per field ensures agreement | [Two independent switches](../composition/feedback.md) can alternate forever. | Explain how each correction affects the other owner's next observation. |
| A later selection always wins | [Two publications](../composition/editions.md) can leave a new announcement over old files in spite of a freshness check. | Protect the selected contents as well as the decision. |
| Marking a decision used before acting is enough | [Two workers](../composition/claim.md) can both act if checking and marking are separate. A single winner can still crash. | Establish exclusion and verify the outcome separately. |
| Two usable final routes imply a safe move | [Both single-endpoint moves](infrastructure/relay-move.md) lose contact in the shared-relay example. | Establish another path or change the interruption agreement. |
| A fresh source pull proves deployment can continue | [Two combinations](infrastructure/first-pull.md) allow the pull while leaving the new image unavailable. | Test a genuinely new artifact after losing the previous sessions. |
| Retrying eventually starts an approved extension | [A verifier waiting for a running process](infrastructure/first-report.md) can wait on the very right it enables. | Identify an independently available first observation. |

## How to reproduce a counterexample

Keep the participants' assumptions intact. Change only the order of
permitted operations or the set of surviving inputs. Follow what each
participant can see at its own decision. Compare the resulting state
with the promise made outside.

The linked exercises include their local rules. Counts of possible
orders are useful for checking the reasoning. They cannot estimate the
probability of a production incident.

For any proposed fix, ask which assumption it changed. Verify that
assumption at the actual boundary in the [small trial](trial.md).
Keep the [remaining uncertainty](unresolved.md) visible.
