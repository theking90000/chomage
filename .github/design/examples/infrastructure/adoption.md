# Begin with an existing service

[Design](../../README.md) / [Infrastructure example](README.md) / [Ownership](ownership.md)

The team already operates `notes.example.test`. Someone maintains its
address by hand. The first proposed declaration happens to contain the
same addresses in a different order. What has the team delegated?

```text
     Provider               198.51.100.11   198.51.100.10
     Declaration            198.51.100.10   198.51.100.11

     Same address set       yes
     Owner of future edits  unknown
     Right to remove it     unknown
```

## Choose the intended relationship

**Use the service.** A consumer can rely on a separately supplied name
under its existing agreement. The consumer may verify the endpoint.
If that consumer goes away, the provider record stays.

**Observe the service.** A permitted observer can identify a difference
and report it. It may have no provider write access. Adding an alert
is a separate choice from enabling automatic repair.

**Maintain the record.** The current authority assigns the exact account,
zone, name, record type and managed fields. Establish the prior writer's
[handover](handover.md) where necessary. Bind the assignment to evidence
that survives the observer's restart. State separately what the owner
may do when the request ends.

## Adopt without disturbing the current value

If the assignment is established through an existing protected provider
contract, no second ownership database is necessary. A change to that
assignment may be required even though the address set needs no write.
A similar-looking label that any requester can edit is insufficient.

Restart the new owner with no local history. Verify it can establish the
assignment again. On a disposable target, change one managed address
and a separately owned validation record. Only the address should be
corrected. Withdraw the declaration and compare the result with the
agreed retention rule.

## Try replacing the object under the same name

An assignment can cover a particular provider object or the long-lived
responsibility for a name. The former can end when the object is replaced.
The latter may permit recreating a missing record under current authority.
Select the intended meaning before deciding whether a disappearance is
drift.

Apply the same distinction to existing equipment and data. A team that
chooses to use a running database has not thereby assigned control of its
storage or destruction to the application release.
