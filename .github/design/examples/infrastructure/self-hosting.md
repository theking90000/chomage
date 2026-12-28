# Can the installation host its own repository?

[Design](../../README.md) / [Infrastructure example](README.md) / [Git host choice](git-host.md)

Move the private Git service onto the equipment whose configuration
it stores. The service is now also an application the team wants to
maintain. What survives a restart?

```text
     +------------------- installation -------------------+
     |                                                    |
     |  Git service ------> publisher ----> desired state |
     |       ^                                  |         |
     |       +--------- release owner <---------+         |
     |                                                    |
     +----------------------------------------------------+
```

A cycle can keep working when a native supervisor retains a valid
request for the service and can obtain its image, data and access
without another pull. Test losing each of those conditions.

## Different losses, different obligations

| What disappears? | What could repair it? |
|---|---|
| A serving process | A supervisor with the existing request and usable data |
| The publisher | Its independently maintained assignment and [first image and access](first-pull.md) |
| The repository volume | A verified independent copy of the necessary history, with account and acceptance information |
| All machines and the computer | Surviving material and independent authority to establish new equipment, source and access |

A repository containing its own backup policy cannot prove that a
backup was made or that an authorized replacement can read it.

## Break the cycle at the smallest useful point

Suppose an independent archive holds the accepted history and the team
can authenticate the relevant choice. Make that selection available
through a trusted source the replacement can already read. It can supply
the ordinary host and release intent for the Git service. Reestablish
the content and the rules that govern future changes. Verify the origin
before relying on it again.

```text
    Independent history + access ----> restore a usable source
                                               |
    Current decisions and limits ------------->+
                                               v
                                  resume ordinary publication
```

An archive of commits may omit repository settings, accounts, protected
references or artifacts stored elsewhere. A working tree can also omit
the evidence needed to establish accepted history. Test the actual
material preserved for the failure the team cares about.

If the old service can return, establish [which origin governs](move-source.md)
before permitting competing updates. If current authority cannot be
established, limit recovery to independently permitted operations.
Restoring bytes confers no blanket right to publish.

This choice saves a dependency on an outside Git service. It increases
what the team must preserve independently and demonstrate after loss.
