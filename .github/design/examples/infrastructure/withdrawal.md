# When a declaration disappears

[Design](../../README.md) / [Infrastructure example](README.md) / Withdrawal

Deleting a declaration expresses a change in intent within its source's
scope. Each effect owner must determine what that change permits in its
own domain. A single generic prune operation cannot make that decision
for a DNS record, a database and a machine.

```text
  Expected effects for this scope       Observed owned effects
                  |                                |
                  +--------------+-----------------+
                                 v
                     Compare stable identities
                                 |
              +------------------+------------------+
              |                  |                  |
          Still wanted      No longer wanted    Uncertain
              |                  |                  |
         Reconcile        Apply domain rule      Preserve
```

## Evidence before cleanup

1. Establish [complete current intent](publication.md) for the relevant
   scope. Verify that every independent justification has ended.
2. Identify the same target, the owned effect and any remaining users.
   Reconstruct this evidence independently of the deleted declaration.
3. Establish what withdrawal means here, what must be retained, and
   whether this actor can perform the cleanup now.
4. Recheck against the actual target before the change. Verify the result
   on a fresh read. If a replacement appeared, leave it alone.

Discovery of previously owned effects must survive an empty desired set.
For example, scanning only namespaces still mentioned in Git will miss
the last owned permission in a namespace. Use a protected inventory of
owned effects or an appropriately scoped discovery mechanism. If neither
is available, cleanup is unresolved.

## The same edit has different consequences

| Confirmed change | What its owner may do | What survives by default |
|---|---|---|
| Remove an endpoint publication | Withdraw the exact owned record after checking dependents | Other names and validation records |
| Remove one request for shared access | Recompute all justifications | Rights still justified elsewhere |
| Withdraw an application | Retire the owned workload under its retention contract | Retained data, independent backups and shared definitions |
| Withdraw a machine enrollment | Stop maintaining the installation | The machine, its disk contents and observed identity |
| Remove the final consumer of a stored key | Reassess future access and custody | Recovery material and any copies already disclosed |

A missing dependency is a different observation. If a key disappears while
the application still requests it, report loss of access. Never infer that
the application or its data should disappear.

Preserving state under an uncertain withdrawal does not extend an
[independently established deadline](expiry.md). Keep that distinction
visible when an operator asks whether access has actually ended.

## Prove that cleanup can finish

Removing the only agent able to clean up its effects can strand them.
When cleanup is required, retain the responsible writer and the minimum
access it needs until absence is verified or responsibility is explicitly
transferred. No amount of waiting creates missing authority.

Before deleting a parent object, inspect its transitive effects. A native
cascade that would erase retained data requires a different ownership
arrangement or explicit approval of the destructive change.

Try [removing the service and retaining the data](retirement.md) after
the release is already running.
