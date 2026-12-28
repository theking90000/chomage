# Withdraw a service while retaining its data

[Design](../../README.md) / [Infrastructure example](README.md) / [Data and recovery](data.md)

The team removes `notes` while retaining `team-notes` and its recovery
points for an agreed interval. A second application still uses the
certificate issuer and the backup store.

```text
   Removed request for notes                Continuing obligations

   public route ----+                       database retention
   workload --------+--> retire             independent recovery access
   runtime access --+                       backup store and shared issuer
```

## Which effects may disappear?

| Owner | Evidence needed before withdrawal |
|---|---|
| Route and name owners | Exact owned entries, remaining uses, client obligations and a safe response to stale addresses |
| Release owner | Confirmed withdrawal, drained work as required and proof that uninstall will preserve retained data |
| Access owner | End of this consumer's justification, other remaining requests and any rights still needed for cleanup |
| Dataset owner | Actual writer exclusion, final consistent content and a separately justified retention policy |
| Backup owner | Recovery obligations, dependencies between points and access through the retention interval |

Check what each owner's **native deletion** would do. If deleting a
namespace deletes the only key that can open a retained backup, restoring
that key independently becomes a prerequisite for the deletion. If a
release uninstall would drop the database, withhold that action and
resolve the ownership conflict.

## What remains active?

Keep a suitable owner for each remaining obligation. A stopped service
may still need protection against storage loss, verification of recovery
points and renewal of access to the retained data. A backup expiry timer
cannot determine whether another retained backup still depends on it.

Separate stopping new user writes from revoking the last cleanup
credential. A fresh observer must be able to establish which effects are
gone and which were deliberately kept. Restart halfway through retirement
and confirm that only outstanding, justified changes resume.

An expired retention interval permits a new evaluation. Any destructive
operation still needs evidence of the exact target, authority and the
[decision required for the loss](confirmation.md). Reintroducing the same
application name cannot silently adopt or destroy the previous dataset.

See [withdrawal](withdrawal.md) for proof that an absent request is real.
If the team wants to [replace Chomage but keep the application](../exit.md),
the service remains desired. Transferring responsibility changes which
actor may maintain it.
