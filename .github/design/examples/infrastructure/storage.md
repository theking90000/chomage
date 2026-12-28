# A volume name cannot identify the user's data

[Design](../../README.md) / [Infrastructure example](README.md) / [Data and recovery](data.md)

The `notes` workload connects to `team-notes`. Suppose the database
itself uses a volume called `data`. A newly created volume could have
the right name, size and mount path and still contain none of the team's
notes. The application needs the logical database. Only the database and
storage owners need to agree on the volume.

```text
  Application intent ------> logical dataset team-notes
                                     |
                         verified binding and lineage
                                     |
                                     v
  Storage provider --------> concrete volume or database
                                     |
                              controlled attachment
                                     v
                             Database process
```

## Name the separate effects

| Effect | Owner | Verify |
|---|---|---|
| Need for storage and its retention | Application or dataset declaration owner | Existing data, new allocation or recovered copy is explicitly intended |
| Physical allocation | Selected storage provider or its native controller | Stable provider identity, capacity and location |
| Binding and attachment | Selected storage or workload owner | The intended workload can use exactly the intended volume |
| Application consistency | The owner that understands the data format | Correct lineage, usable schema and agreed write semantics |
| Protection against loss | [Backup owner](backup.md) | A usable recovery point beyond the stated failure boundary |

When two effects share a native controller, keep that controller's
ordinary contract. Where a database service already owns its storage,
an application should request that service through its native interface.

## Three cases for a missing volume

**New allocation.** A verified request establishes a new dataset with no
prior contents to preserve. The provider can create it within the approved
limits. Record enough evidence to recognize the allocation after a lost
response.

**Existing dataset.** The expected binding has disappeared. Discover
the actual provider object by its durable identity. If the mapping cannot
be established, withhold empty initialization and preserve every possible
copy.

**Restoration.** The owner selects a particular recovery point and a
separate destination. Verify the restored lineage before rebinding the
application. Do not equate the restored volume's new physical identifier
with the identity of the old one.

## Move or withdraw

For a single-writer dataset, prevent the old writer from committing before
establishing a replacement. A disconnected process may still be running.
Check the storage system's actual exclusion guarantees. If they cannot
be established, report the risk and keep the replacement from writing.

Inspect what removing a workload, claim, namespace or storage policy
would delete indirectly. Ensure the provider retains the data when that
is the agreement. If it cannot, fix the binding before enabling automatic
withdrawal.
