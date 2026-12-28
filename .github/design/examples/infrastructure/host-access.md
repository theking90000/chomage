# Who can do what to one host?

[Design](../../README.md) / [Infrastructure example](README.md) / [Machines](machines.md)

The [enrollment proposal](../../../talos-enrollment.md#what-does-when-authorized-mean)
asks what “when authorized” means. Separate the effects before deciding
whether the same actor should own all of them.

```text
     Request for beacon
             |
       decision about this target
             |
             +--> inspect via an existing authenticated service
             +--> obtain access to a private transport
             +--> change a persistent setting
             +--> approve or execute a particular destructive change
```

None of the arrows implies any of the others. A deployment might be
unable to enforce some of these distinctions.

| Candidate operation | What can constrain it? | Where a proposed separation can fail |
|---|---|---|
| Read the selected machine | The declaration source and API | A caller can also substitute the independent machine assignment. |
| Observe the boot source | A verified, restricted inspection facility | The only credential grants unrestricted host access. |
| Join as `laptop` | Control of that member's private key and the network policy | One process holds keys for multiple unrelated members. |
| Authenticate to the host API | Its own verified client assignment | A working network path is mistaken for the right to configure the machine. |
| Change host settings | A target capable of enforcing scope, or a trusted owner holding broader access | A nominally restricted caller can change what the broader owner applies. |
| Erase a disk | A trusted enforcer of the exact reviewed decision at the effect | The requester can bypass the decision through an unrestricted credential. |

## If the only available SSH credential is root

Giving that credential to an inspection process entrusts the process
with the actual power of the account. A record saying “inspect” cannot
narrow it. Consider an independently trusted inspector with a constrained
public result, use an existing narrower interface, or decline unattended
inspection. Account for the inspector's real powers in each arrangement.

The same applies to a transport library inside an enrollment agent.
A library boundary organizes code. It cannot protect a private key from
the process using it.

**Open.** For the first actual machine, identify the available controls
and the owner of the [one-use decision](confirmation.md). Until then,
the host example permits a design discussion of observation and safe
correction. It establishes no permission to contact a machine.
