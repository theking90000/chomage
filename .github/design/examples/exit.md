# Can the team remove Chomage and keep the service?

[Design](../README.md) / [Examples](README.md) / [Team's test](team.md)

A team has adopted a working arrangement. It wants to replace every
Chomage-specific component while retaining its service, data, automation
and ability to rebuild. A client should still reach the same note through
the same name. The next accepted update should still work.

```text
     Before     chosen owner ------> native request ----> running service
                                          |
                                      keep this
                                          |
     After      replacement -------> native request ----> running service
```

## Which intent changed?

Stopping a process, transferring its responsibility and withdrawing a
service are different requests. In this exercise the service stays
desired. An action that makes the old publisher prune its managed objects
would implement the wrong request.

| Effect to preserve | What a replacement must establish before retiring its predecessor |
|---|---|
| Application selection | It can reproduce and maintain the approved native request, including the fields it leaves alone. |
| Data access | A restarted workload can independently obtain its approved input. A mounted value surviving in a running process is insufficient. |
| Name and certificate | It can maintain the same destination and renew the identity clients see. |
| Recovery | A clean installation can still identify and restore a usable copy under current authority. |
| Existing equipment | An authorized owner can identify the machines and use their management paths without the old process. |

A preexisting native owner may already maintain most of these effects.
Keep it. For each actual transfer, preserve ownership evidence and
[exclude delayed writes](infrastructure/handover.md). If a component
provided the only usable interpretation of an encrypted declaration,
establish an approved replacement custody path before removing it.

## Test the exit after the old system is gone

On a disposable copy of the installation, make the former components
unavailable. Restart the replacements, change one managed field, select
a new approved release, renew access and read the earlier note. Try a
restore using only what the team would retain. Check that the old writer
cannot still change the result.

A need to redesign the application or recover undocumented private state
identifies a costly dependency. Needing a replacement for a genuinely
useful service can be entirely reasonable. Name precisely which behavior
the team would lose without it.

The [deletion test before building](infrastructure/deletion-test.md)
asks whether to introduce a component. This exercise asks whether the
team can still choose differently after relying on it.
