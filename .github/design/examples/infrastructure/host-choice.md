# Does this installation need a Machine resource?

[Design](../../README.md) / [Infrastructure example](README.md) / [Machines](machines.md)

The team wants to operate on an existing host. Start with one consumer
and no Chomage inventory.

```text
     Installation request ---- existing provider identity ----+
                                                              v
        Trusted provider assignment -----------------> host owner
```

Assume the provider can supply an independently verified target, the
attachment of a specific disk and a permitted management path. The
installation owner can compare the requested target with that assignment.
Introducing another editable alias creates a new way to disagree about
the target. Remove it unless someone needs the additional choice.

## Add a genuinely independent decision

A team that owns equipment assigns a particular provider instance to the
name `beacon`. A separate team may choose the release on `beacon` but
cannot substitute the machine. An inspection tool also needs to follow
that assignment after replacement.

```text
     Equipment team ----> protected assignment for beacon
                                        |
                       +----------------+----------------+
                       v                                 v
              inspection owner                 installation owner
                                                        ^
                                          approved release request
```

If the provider can already express and protect this assignment, both
consumers can use it there. Otherwise a shared declaration might be
valuable. It needs a publisher entitled to make that decision and a
consumer able to bind it to a real target.

The current [Machine contract](../../../machine.md) supplies a name and
optional access details. Its reconciler maintains only the definition.
It cannot prove an independent equipment assignment merely by serving
the kind. An address or a provisioning host key may be useful for contact
while leaving the long-lived machine and disk binding unresolved.

## What should remain outside the declaration?

Changing a selected release must not change who chooses equipment.
Changing the management path need not change the desired operating
system. A temporary SSH path can disappear after installation. Keep
each decision with its owner.

If a single installation owner can already obtain every needed fact
from the authoritative inventory, a separate resource definition may
be avoidable. The need for a trustworthy [physical binding](first-contact.md)
survives either choice.
