# When a small implementation detail changes the design

[Design](../../README.md) / [Infrastructure example](README.md) / [Earlier proposals](prior.md)

Assume the team has deliberately selected the existing Machine contract
for an installation. The accepted outcome is that a Machine declaration
can be served. A proposal adds a connection test before reporting that
the definition is ready.

```text
     Agreed observation                   Proposed extra dependency

     definition matches                   definition matches
            |                                    |
       API serves it                        API serves it
                                                 |
                                        every host answers SSH
```

Make one declared machine unreachable. Under the agreed contract this
does not affect whether the API serves the definition. Under the new
rule the same participant now needs network reachability, host identity
evidence and potentially a credential. A declaration-only consumer can
fail because an unrelated host is offline.

The test exposed a different promise. If live inspection matters, find
the consumer that actually needs it and determine who can establish the
observation. Keep that decision out of the definition owner.

## Find less visible changes the same way

| Proposed shortcut | Change one fact | Observable difference |
|---|---|---|
| Use a fixed management address when the selected member is missing | Remove the declared source while leaving another path available | The caller silently acquires a different identity or path. |
| Require a shared runtime to report delivery | Replace a child with an independently supervised equivalent | A valid observation becomes unusable because its process has a different parent. |
| Treat the last successful observation as current | Replace the target under the same name | A prior success can now authorize an effect on an unrelated object. |
| Generate a credential when no runtime copy is visible | Lose the target API but preserve the database | The replacement can cut off access to existing data. |
| Watch the whole repository for one group's cleanup | Make an unrelated group's declaration invalid | An independent withdrawal becomes blocked without a shared reason. |

In each case the revealing question is which observable decision changed
and who now has to supply something extra. A successful demonstration
with every dependency present would conceal that difference.

## When the contract itself is under review

Remove Machine entirely and try the [provider inventory](host-choice.md).
The question is now whether the team still obtains the selection it
needs at a lower cost. An argument for this alternative cannot justify
quietly changing the behavior of an implementation that still promises
the original contract.

Use the [engineering workflow](../../../engineering-workflow.md) when
turning an agreed choice into a change. The examples here are candidate
designs. Selecting an interaction for an implementation remains a
separate decision.
