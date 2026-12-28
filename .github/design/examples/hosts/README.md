# Two machines that answer to different owners

[Design](../../README.md) / [Examples](../README.md)

Keep the ambition of starting with existing machines, delegating work
and recovering without either machine. Change how this team chooses to
publish software. Assume its application also ships as an ordinary
package and can use a database over an authenticated connection.

One machine serves the application. The other runs the database. The
team has host supervision on each machine. A package service, a name
provider and a backup store survive independently of both. Use their
existing interfaces.

```text
     Team chooses a release          Team chooses a retention period
               |                                  |
               v                                  v
        Package service                      Backup service
               |                                  ^
       approved edition                     verified copy
               v                                  |
         Host beacon -------- read and write -> Host atlas
         application                              database
               ^
               |
      Reader via stable name
```

## What does each machine know?

The supervisor on `beacon` maintains the selected package, its configuration
and its running process. It verifies the source through an independently
established subscription. The application receives a database address
and limited access through its normal configuration.

The owner on `atlas` maintains the database and application account.
It supplies a consistent export under its native contract. The backup
owner verifies retained recovery points and access after loss. Neither
needs to know who approved an application update.

An existing edge owner maintains the public name and the server identity.
It needs a verified serving destination. A replacement can keep a stable
address when the environment supports that, or provide a new destination
under the same ownership agreement.

## Disconnect the computer

An ordinary release selection should reach `beacon` without changing
`atlas`. Interrupt the download. The previous working release must remain
usable under the chosen update policy. Stop the application and verify
the supervisor restores the selected package. Restart the supervisor and
test renewal of every subscription and credential it depends on.

This is conditional on the actual native facilities. If a team must write
software to discover the selected edition, enforce scope or recover a
lost assignment, include it in the comparison.

[Replace either machine](replacement.md), or
[change the source of the selection](selection.md) while leaving the
runtime arrangement alone.
