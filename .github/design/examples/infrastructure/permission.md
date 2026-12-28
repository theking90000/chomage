# What makes this particular change permissible?

[Design](../../README.md) / [Infrastructure example](README.md) / Conditions on an effect

A working credential answers only part of the decision. Consider an agent
with a token that can edit an entire DNS zone. Two identical requests for
`accounts.example.test` arrive. One comes from the approved owner of that
name. The other comes from a writer limited to `notes.example.test`.
The actual record and the token are identical. The decisions must differ.

```text
  Who directed this change? ------+
  Which target will it reach? ----+--> DNS owner --> Provider
  What will actually change? -----+        |            |
  Which limits apply now? --------+    check scope   enforce token
```

If the publication boundary already enforces the exact scope and preserves
the necessary evidence, the consumer can use that evidence. Where it
doesn't, the consumer needs another trusted observation or a narrower
means of acting. A self-declared field in the request cannot establish
the writer's authority.

## Find the boundary that can prevent the effect

| Question | Example of a satisfactory answer |
|---|---|
| Can the actor perform the operation? | A provider accepts this account for changes in the intended zone. |
| May this source direct that operation? | A protected assignment covers exactly the requested name and destination. |
| Is the actual change justified? | The verified record belongs to this agent and differs from current intent. |
| Is additional consent required? | A destructive change has a current confirmation for the exact reviewed effect. |

For a read, ask the relevant questions before disclosure. For a write,
check the resulting effect, including indirect effects. A writer may
select a chart that installs a controller able to act far beyond the
application. Evaluating only the initial object would miss that power.

## Does a permission need its own reconciler?

```text
  Maintain the name                       Maintain access to the name

  address differs                         writer assignment differs
        |                                           |
  may I change this record?               may I change this assignment?
        |                                           |
  correct and verify the record           correct and verify the right
```

On the left, permission is a condition on an effect. On the right, a
specific right is the effect another owner maintains. That owner still
needs permission for its own action. The same rule applies in both cases.

If a protected provider account already supplies the required access,
the right-hand side may be entirely outside this installation. If the
team wants the assignment continuously maintained, trace that owner's
authority to an independently established limit. An author who can edit
both the assignment and the only rule restricting it effectively
controls both.

## How small can the model be?

Suppose a provider account can edit exactly the intended zone, the
entire zone belongs to one trusted author, and every allowed edit is
within standing policy. The agent can check the trusted source, compare
the record and use the provider directly. Duplicating the same rights in
a generic policy store adds another state to reconcile.

A separate permission contract earns its place when an owner cannot
distinguish two required decisions using existing evidence. First specify
the missing fact, who is qualified to supply it, where it is protected and
which actor can enforce it. Prove that the proposed contract closes the gap.

**Open.** Whether a shared authorization model improves these decisions
remains undecided. This proposal assumes no universal permission CRDs.
When a necessary check is unresolved, stop that effect. Missing policy
cannot silently widen the environment.

Try [removing the proposed records](policy.md). See
[which actor is involved](identity.md), [indirect control](indirect-access.md)
and [exact confirmation](confirmation.md).
