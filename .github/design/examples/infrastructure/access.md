# What rights should actually exist?

[Design](../../README.md) / [Infrastructure example](README.md) / Access to a target API

A release of `notes` uses a worker to read one configuration object.
Someone may approve a much wider set of rights for trusted software.
Creating all those rights would give this worker powers it never requested.

Three questions can have three different answers.

```text
  What does this workload need? ------> One named read
  What may it receive here? ----------> A bounded family of reads
  What can it already do? ------------> Observed effective access
```

## Derive a finite desired set

For one target, identify the exact workload assignment and the current
complete set of its requests. Evaluate each concrete request under the
independently approved limits. A narrow, fully justified request can be
materialized as a right the provider can actually enforce. Preserve the
reason for each decision. Keep unjustified and uncertain requests visible.

Avoid deriving intent by enumerating every possible operation in a
policy. The owner of a policy can authorize future operations that no
application currently needs.

```text
  Approved release requirements ----+
  Verified workload assignment -----+--> Compare with observed access
  Independently approved limits ----+              |
                                          target-specific writer
                                                   |
                                        native enforcement point
```

The planner of this comparison and the writer can be one agent. If two
independent reconcilers share Resources, exchange their evidence there.
A writer cannot certify its own authority by publishing its preferred
result. Protect the actual changes at the enforcement boundary.

## Worked example

In the scope of one verified target API, the worker requires this operation
from the [Kubernetes vocabulary](../../../kubernetes-capabilities.md).

```yaml
action: kubernetes.chomage.dev/v1/get
target:
  resource: configmaps
  namespace: notes
  name: display
```

The release establishes the need. A protected assignment identifies the
workload that may exercise it. A native access owner maintains only the
owned rights covered by both. Verify the resulting access as the intended
principal. Check an adjacent operation that should fail, such as reading
a different configuration object. A broader existing binding can defeat
isolation even if the new objects are perfect.

If the requested effect cannot be represented faithfully, block the
affected requirement. Replacing a named read with collection access
would change the actual effect.

## Withdrawal and uncertainty

| Observation | Response |
|---|---|
| A second independent requirement justifies the same right | Keep the right while either justification remains valid. |
| A source is still loading | Withhold new rights that depend on it. Do not treat the partial list as a cleanup inventory. |
| An independently confirmed prohibition invalidates all paths | Prevent further use where enforceable. Reconcile owned access under separate cleanup authority. |
| The last request is gone from a complete inventory | Locate the old assignment even if its namespace is absent from current requests. Verify ownership before removing it. |
| An unowned binding still grants access | Report remaining exposure. Removing an owned binding alone cannot establish revocation. |

Try [losing policy access just before expiry](expiry.md). A promise
about the latest permitted use depends on the enforcement point.

**Open.** Each installation needs a protected source for both the complete
request set and historical ownership of the rights it projects. The
[publication contract](publication.md) spells out the proof needed. The
[permission decision](permission.md) alone cannot supply that set.
