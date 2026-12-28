# Chomage as composition

**What can independent systems accomplish together that none of them
can accomplish alone?**

Imagine discarding the entire project. We still want to change the world
by describing an outcome, leave the participants to maintain it and
understand a failure by following a small number of interactions.
Every previous design choice is up for challenge, including this one.

```text
  From outside

          conditions we can supply ----> [ S ] ----> result we can verify

  Look inside S

          +------------------------- S -------------------------+
          |                                                     |
          |     [ A ] ---- makes a condition observable ---+    |
          |                                                v    |
          |     [ B ] ---- supplies another condition -> [ C ]  |
          |       ^                                        |    |
          |       +----------- observes an effect ---------+    |
          |                                                     |
          +-----------------------------------------------------+

  Zoom out

          [ S ] ---- participates in a larger composition ----> [ T ]
```

The interesting design decision is the boundary. From outside, a team
should be able to rely on S without learning its internals. Inside, a
maintainer should be able to change B by understanding its own behavior
and the few interactions that cross its boundary. A change to B can still
break the whole. Show how the participants influence each other and
test the resulting behavior.

An agent here means a participant that observes its surroundings and
acts on a condition it owns. An existing system may already do the job.
A composition can play the same part in another arrangement. Its boundary
can be drawn without adding a single program.

## Read the argument

[Try removing every agent](composition/necessity.md).
[Build a composition](composition/README.md) from an observable outcome.
[Try to break it](composition/counterexamples.md) by removing an input,
changing the timing or replacing a participant. Ask whether a maintainer
can [change just one part](composition/maintenance.md). Then
[compare concrete arrangements](examples/README.md) that make different
choices about how to achieve the same result.

The decision to write Chomage-specific software comes last. If removing
it leaves the promised behavior intact and the system equally easy to
operate and maintain, leave it out.
