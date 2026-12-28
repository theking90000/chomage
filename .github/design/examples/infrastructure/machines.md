# From an existing machine to usable capacity

[Design](../../README.md) / [Infrastructure example](README.md) / Machines and networks

An operator has two machines called `beacon` and `atlas`. One already boots
the intended operating system. The other still offers provisioning access.
The same reasoning applies to both. Naming either machine alone requests
no change to its disks.

```text
  Installation intent --------+
  Machine and optional access +---> One owner of host configuration
  Current network views ------+             |               ^
                                            |               |
                                      corrections      observations
                                            |               |
                                            v               |
                                      Identified machine ---+
```

## Separate the conditions

| Condition | Who can establish it? | What a fresh observer can check |
|---|---|---|
| A Machine declaration is readable | The definition owner and the declaration publisher | The expected contract and selected instance |
| The contacted host is the intended one | The agent about to operate, using independent evidence | Stable machine identity and the authenticated peer |
| The desired peer routes are unambiguous | The network planner | A complete current membership and corresponding views |
| The host runs the intended installation | The exclusive owner of that configuration | Actual boot source, persistent state and active settings |
| The host contributes to the intended service | The owner of that service's membership | The expected member in the correct service and the health it promises |

The last row might be irrelevant. A standalone host can be the entire
desired outcome. An already provisioned service can also supply capacity
without Chomage managing its machines.

## How to read this part of the design

1. [Contact and identity](first-contact.md) separates a way to connect
   from proof of the machine across a reboot.
2. [Two network views](private-network.md) separates configuring the host
   from reaching it.
3. [Installation evidence](installation.md) explains the safe outcomes
   of a restart during installation.
4. [Changing a live network](network-changes.md) tests the moment a
   correction might remove the only working access path.
5. [Cluster formation](cluster.md) adds an optional service membership
   without introducing a second writer of host configuration.

These questions are independently reviewable. The list specifies no
installation order. For the case of one exposed host, start with the
actual missing condition.

Try [removing the separate Machine declaration](host-choice.md).
Then [compare two possible boot sources](host-proof.md) that answer the
same version query.
