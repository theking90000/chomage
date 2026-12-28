# What an agent can observe and change

[Design](../../README.md) / [Infrastructure example](README.md) / Environment

An environment is the part of the world available to one agent. Start
by asking which conditions that agent can observe directly, which facts
it must obtain from a trusted source, and which effects it can actually
produce. Choose where to run it after answering those questions.

```text
 Trusted setup or parent             Independently managed systems
     |                                              |
     | initial access                  current facts and limits
     v                                              v
 +-----------------------------------------------------------+
 | Agent                                                     |
 |  Identify scope -> observe -> compare -> check conditions  |
 +--------+------------------------------------------+-------+
          | observations for peers                   | corrections
          v                                          v
    Public contracts                            Managed target
```

## Initial access and discovery

A source cannot be the sole means of obtaining the first credential
needed to read that same source. Draw the dependencies until each path
reaches something independently available. Examples include an existing
authenticated session, a trusted checkout on a new computer or a restricted
account supplied by a host.

If a parent maintains access for a child, that is the parent's own
condition to reconcile. The child discovers its domain inputs through
their public contracts. It can say which dependency is unavailable without
knowing how the parent was installed.

## Describe the environment by its effects

Two instances of the same publisher can have different scopes. Here the
records belong to separate zones.

| Question | Publisher A | Publisher B |
|---|---|---|
| Which source may direct it? | Approved requests for zone A | Approved requests for zone B |
| Which facts can it observe? | Endpoints in scope A | Endpoints in scope B |
| Which external account can it use? | Writer for zone A | Writer for zone B |
| What must remain unavailable? | Credentials and writes for B | Credentials and writes for A |

Move either publisher to another host. Re-establish and verify those
conditions there. Its decision about the same record should be identical.
A process name, a place in a tree or a physical location conveys no right
to act.

## When a condition disappears

A closed connection ends one observation path. A lost credential blocks
the actions that need it. An expired observation cannot justify a change.
None of these events establishes withdrawal of the declaration or loss of
the actual target.

Before moving work, test a restart with the old host disconnected. If a
publisher still requires a file, private operation or interactive decision
only available there, document that dependency or change the assignment.

## Questions for a proposed environment

- Can the agent authenticate its source and target after it loses all
  process state?
- Can someone who controls its inputs redirect a more powerful operation?
- Which inputs may the agent pass to a child? Which must remain with their
  holder?
- Which effects would a second copy compete to own?

The environment is specific to the agent. These questions require no
universal list of environment fields.
