# Do these decisions need three resources?

[Design](../../README.md) / [Infrastructure example](README.md) / [Conditions on an effect](permission.md)

The [earlier proposal](../../../authorization.md) distinguishes a protected
policy, authority delegated to a holder, and evidence about a relationship.
The [implementation guide](../../../implementation/authorization.md)
represents them in several records. Remove the records and try a real
decision again.

## One team, one name

```text
     Permitted requests for notes.example.test
                            |
                            v
             DNS owner with narrow provider access
                            |
                      owned record
```

Assume a provider can restrict the writer to this exact record, the
request source is independently controlled by the same team, and every
permitted change falls within its standing authority. No other party can
submit a request or redirect the writer. Maintaining the record needs no
additional approval store, delegation chain or relationship publisher.

## Change one assumption at a time

| New requirement | Fact now required | Existing place to look first | Earlier candidate |
|---|---|---|---|
| Several active writers must follow a particular current policy even after a rollback | Which limits are authoritative and current for this effect? | An independently enforced provider policy | `ApprovalSet` |
| An allocator can authorize future teams within a subset of its rights | Who delegated which rights to this holder and which limits still apply? | The provider's existing delegation and revocation model | `Grant` |
| Only workloads independently verified as belonging to an approved release may use a right | Who established the assignment, on what evidence and until when? | A trusted workload assignment owner | `Relationship` |

Each row stands alone. A workload assignment can be verified without a
chain of delegation. Delegation can use an existing provider without a
new approval record. One owner able to establish and enforce the whole
decision may need no exchange at all.

## When separate records would help

An assignment can expire tomorrow while policy stays unchanged. Two
issuers can independently delegate the same right. A verifier may be
trusted to attest workload identity but forbidden to grant access.
Combining their editable fields into one record could give any one of
them control over the others.

Separate publication is useful only if it preserves those differences.
Prove the source, binding, freshness and enforcement of each required
fact. Verify what happens when one issuer revokes and another still
justifies the effect. Compare the [actual rights](access.md).

An [irreversible disk decision](confirmation.md) creates another question.
An existing decision and a still-unused decision are different facts.
Adding a generic grant cannot establish the latter.

**Proposed first trial.** Use the narrowest real provider and source
controls available. Introduce a shared decision contract only for a pair
of real consumers that need the same missing decision, or a single
consumer that must obtain it from an independent publisher. No record
in this table is required simply because a process moved.
