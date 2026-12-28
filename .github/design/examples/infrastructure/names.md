# One owner per published record set

[Design](../../README.md) / [Infrastructure example](README.md) / [Service access](service.md)

A route owner publishes the intended destination of `notes.example.test`.
The DNS owner decides which records it can maintain for that destination
and verifies the actual provider state. A declaration editor never needs
the zone's writer credential just to request a name.

```text
   Approved name and audience    Current endpoint observation
                  |                          |
                  +------------+-------------+
                               v
                  Compare owned record set <---- Provider read
                               |
                         Guarded difference
                               |
                               v
                         Provider write -------> Reobserve
```

## Name the exact effect

Consider a managed address set with two entries. Use synthetic values
for this example.

| Declared and observed facts | Value |
|---|---|
| Verified account, zone and name | Team account, `example.test`, `notes.example.test` |
| Owned type | A |
| Desired addresses | `198.51.100.10`, `198.51.100.11` |
| Observed addresses | `198.51.100.11`, `198.51.100.10` |
| Result | The unordered sets agree. No write. |

Treat other record types and provider settings as independently owned
unless the contract explicitly includes them. If a provider replaces
the entire set, a writer cannot safely assume it owns only one entry
alongside independent writers. Establish a common set owner or leave
the contested record alone.

The example assumes responsibility for this record is already established.
If it existed before the first declaration, [check the assignment](adoption.md).

## A blank answer has several meanings

- A service can be waiting for its first address.
- Its publisher may be unreachable.
- An authorized change may genuinely withdraw publication.
- The provider may have lost a record that is still required.

Only a verified withdrawal and sufficient ownership evidence justify
removing a managed record. When a published address has been reassigned,
evaluate exposure immediately. An independently verified requirement to
prevent unsafe traffic can justify containment under its own authority.

## Interrupted publication

The intended set changes to `198.51.100.20`. A provider write times out.
Read the provider again and compare the entire owned set. If it already
matches, avoid another write. If the target changed concurrently, reassess
scope and ownership before applying a correction. If the provider cannot
guard an unsafe read-modify-write, require an exclusive writer or withhold
that operation.

A resolver can still have an earlier answer after the provider converges.
Expose the separate observations. Rewriting the same record on every probe
cannot force all clients to forget cached answers.

The [timing example](../../composition/time.md) illustrates the difference
between a promise at the source and what a client can rely on.
