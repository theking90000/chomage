# Can existing tools do the entire job?

[Design](../../README.md) / [Examples](../README.md) / [The team's test](../team.md)

Try to meet the team's full request with **zero Chomage-specific software**.
Use native declarations, established tools and explicit human decisions.
A script that has to remember previous work, interpret other agents'
status or retry an uncertain effect would be software to account for.

```text
               Private repository under independent control
                  |                                 |
        host and cluster intent            application intent
                  |                                 |
                  v                                 v
          Host management                    Source publisher
                  |                                 |
       capacity and target API                      |
                  +--------------> Native requests <+
                                         |
                     +-------------------+------------------+
                     v                   v                  v
                Release owner       Data owner      Exposure owners
                     |                   |                  |
                     +---------> Running service <----------+
                                         ^
                            Client saves and reads a note
```

These are roles for candidate tools. Some may already be performed by
the same product. The diagram does not establish that a specific set of
products provides the required interactions.

## Facts the proposal has to earn

- [Bring existing equipment into use](hosts.md) without a private API
  on the operator's computer or a universal installation sequence.
- [Operate the service with that computer off](operation.md), including
  a credential supplied by an editor.
- [Lose the installation](loss.md) and identify what actually remains
  usable after the loss.
- [Compare the designs](comparison.md) against identical requirements
  and decide where to look for missing behavior.

A repository publisher and a target API participate in this example.
Either can be replaced if the interactions that depend on it still work.
A tool's configuration can be as costly to maintain as a small program.
Count who has to understand it, which privileges it needs and what it
takes to restore it.

**Status.** This is a candidate arrangement to test. No native controller,
database, chart, host installer or recovery service is assumed qualified
by this exercise.
