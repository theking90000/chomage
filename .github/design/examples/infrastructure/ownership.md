# Draw the write boundary

[Design](../../README.md) / [Infrastructure example](README.md) / Ownership

Take one proposed change and point to the exact thing that will be
different afterwards. Give that effect a single accountable owner.
A system can have several writers on the same object when their effects
are independent and the target can enforce the separation.

## Example with an unmodified application

```text
  Git publisher      --> release declaration
  Release controller --> desired workload and service
  Workload owner     --> running instances
  Endpoint owner     --> published address
  DNS owner          --> managed records in the provider zone
```

These rows identify responsibility. Several may be maintained by existing
software. Each row has its own drift test. A restart of one instance
does not require another Git commit or another release installation.

| Boundary question | Example |
|---|---|
| Which actual object? | A record in a verified provider account and zone, with a specific name and record type |
| Which part? | The complete managed address set, with a separately owned validation record left untouched |
| Who directs the change? | The approved declarations for that name and destination |
| What proves ownership? | Protected correlation between the source identity and the external object that survives a restart |
| What can race this write? | Concurrent publication, provider-side edits, another owner or object replacement |
| What is the smallest safe change? | A conditional replacement of the owned set, followed by a fresh read |

Before relying on distinct fields, check what the writer actually replaces.
Two tools that each replace the entire object still compete, even if they
care about different fields.

## Several requests for one effect

```text
  Request from A ---+
                    +--> One owner compares the whole set --> Shared right
  Request from B ---+
```

If both requests justify one right, withdrawing A leaves B's justification
intact. The owner needs complete current evidence before concluding that
none remain. When A and B make incompatible exclusive claims, preserve
the contested effect and report both sources. Ordering the writers
differently cannot resolve that conflict.

Sometimes the target already combines several independent contributions.
An example is [a store with separate retention holds](../../composition/shared.md).
Then each participant can own its contribution and leave the aggregate
rule with the store.

## Existing objects

An operator may introduce a declaration after the external object already
exists. Separate these outcomes.

- **Verified ownership.** Compare and correct the owned fields normally.
- **Matching value, unknown ownership.** Report the match and the missing
  authority to manage it. Do not silently adopt it or later remove it.
- **Conflicting ownership.** Stop that change. A deliberate transfer requires
  a way to prevent the previous owner from writing after handover.

A name, label or cached inventory can aid discovery. Use it as proof only
within a contract that protects it against reuse and unauthorized changes.
An object with the same name after replacement may require fresh adoption.

Try [starting from a manually maintained name](adoption.md). Taking
responsibility for future repair need not change its current value.

See [withdrawal](withdrawal.md) for what happens when intent disappears.
When it changes, [check which owners should notice](changes.md).
