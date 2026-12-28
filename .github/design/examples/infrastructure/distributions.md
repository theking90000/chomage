# What belongs in a distribution?

[Design](../../README.md) / [Infrastructure example](README.md) / Composition in practice

A distribution chooses which agents participate and how each obtains
its starting conditions. It can be a single tool, a collection of existing
controllers or an agent maintaining other agents. The place it runs
cannot tell us which of those agents is entitled to act.

## Start with the smallest composition

An operator already has native declarations and a release controller.
An authorized publisher can keep the declarations in sync. The controller
owns adoption of the release. Test this arrangement before adding an
application abstraction or a process supervisor.

```text
   Accepted revision --> Publisher --> Release request --> Existing owner
                                                             |
                                                    Running application
```

Replacing the publisher with another conforming writer requires an
[ownership handover](handover.md). Neither the chart nor the release
owner needs to know which editor produced a change.

## Split work by what needs to survive

The operator wants routine application updates to continue after the
equipment used for provisioning becomes unavailable. Put the necessary
observations and effects within reach of agents that remain available.

```text
                      Accepted Git history
                       /                 \
               host selection        service selection
                     /                     \
            Composition A              Composition B
              machines                  releases
              private network           public routes
              membership                backup checks
                     |                      |
                     +-- usable capacity ---+
```

These letters identify two example compositions. The split is valid only
when each scope has one writer, both have independently established
access to their inputs and B can observe the capacity it consumes.
Either composition can use a workstation, a hosted service or a cluster.
They need no continuously running link to one another.

Try [one concrete placement](arrangement.md) and
[remove one participant at a time](arrangement-loss.md).

If B must also renew its private network configuration during A's
absence, the drawing exposes a missing owner. Assign that precise effect
and the means to exercise it. Moving every privilege in A would exceed
the requirement.

## Test the arrangement

| Change | Question it exposes |
|---|---|
| Disconnect A during a routine release | Can B still obtain current intent, authenticate the target and maintain the service? |
| Recreate B's processes | Can they re-establish identity and observe what is already running? |
| Lose the shared API | Which inputs are durable elsewhere, and which actions must wait? |
| Run a second copy of A | What prevents competing writes when the first copy returns? |
| Replace B's host | Which contracts need a new trusted binding and which remain unchanged? |

See [first access](initial-access.md), [two targets](two-targets.md) and
[agent lifetimes](lifetime.md). The [interaction graph](composition.md)
explains a different aspect of the same installation.

Try [removing the common runtime](execution.md) without changing the
interaction.
