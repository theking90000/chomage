# What if one instruction is enough?

[Design](../README.md) / [Composition](README.md)

A team wants its current manual at a stable address. An existing service
accepts one complete edition and keeps the selected bytes available. It
repairs lost copies, protects previous answers and lets the team verify
the published result.

```text
     Team --- publish edition B ---> Existing service ---> reader
                                            |
                                    repairs its copies
```

In this arrangement one instruction from the team can be enough. The
service already maintains the promise after the instruction. A second
agent continually sending the same edition could overwrite a later choice.

## Remove a guarantee

Suppose the service now acknowledges a copy but never repairs it. The team
still requires the edition to survive a lost copy. What would let the team
meet that requirement again?

```text
     Surviving edition ---------------------+
                                            v
      copy lost --> observable gap --> restore copy --> verify from reader
```

An operator who promises to inspect and repair could be sufficient for
an agreed response time. An existing replication service could already
have the necessary observation and access. A small autonomous participant
could take on a gap neither covers. If there are no surviving bytes,
there is nothing to restore.

## Remove the split

Suppose one trusted publisher can verify both the name and the copy, the
two always change together, and no other owner needs to act on either.
Let that publisher maintain the whole. A new interface between a name
agent and a copy agent would introduce more failure cases to manage.

Now allow independent teams to direct changes to different names while
sharing the publication service. A narrower request may let them change
their names without receiving control over every copy. The split earns
its place through the new independence.

The relevant question is who remains able to detect and correct each
violation after the initiating action has ended. An answer can involve
one instruction, one owner or several participants. Counting programs
cannot establish that the promised behavior is maintained.
