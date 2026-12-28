# Open the box called “Git writer”

[Design](../../README.md) / [Infrastructure example](README.md) / [Git publication](git.md)

A dashboard offers “install notes”. A release bot can request a version
change. An engineer can propose the same edit using ordinary Git tools.
The team wants the same limits and no extra human approval for routine work.

## A possible division of responsibilities

```text
     Engineer ------> proposed difference ----+
                                              |
     Form ----------> native declarations ----+---> publication decision
                                              |           |
     Update policy -> one version change -----+           v
                                                    accepted history
                                                          |
                                                    ordinary readers
```

| Participant | Owns | Needs no power to |
|---|---|---|
| Editor | Express one person's requested change against a known starting revision | Operate the target infrastructure |
| Publication decision owner | Check the actual effective difference, source of the request and permitted destination | Open application secrets |
| Repository writer | Publish exactly the approved change against the expected previous choice | Expand what was approved |
| Repository host | Enforce the accepted update path for that scope | Interpret database or network intent |

These are separate responsibilities. An existing repository service may
already combine several. If a delegated writer can bypass its checks with
a direct push, the separation drawn here does not hold. A host without
the needed distinction can still participate if
[another owner enforces acceptance](git-host.md).

## A request can end after one edit

A human can submit a request once. An authenticated editor can reuse an
existing session under its own limits. It checks each requested operation.
Nothing in the model requires the operator to reenter a provider token
for every request. Supplying an unavailable [DNS token](credential-import.md)
is a different action from authenticating to the editor.

Only promise unattended completion of a pending proposal if some owner
can rediscover the exact request, verify that it is still valid and tell
whether publication already succeeded. If the editor simply prepares an
edit for a person to submit, it needs no durable queue or autonomous agent.

## Interrupt a change

The bot requests `1.4.1` against `r41`. The team changes the release's
workload identity before the bot publishes. An identical version line
can now give the candidate different powers. Recompute the decision
against the new effective request. Do not silently carry the old review
across the change.

If a publish reply is lost, inspect the accepted history and the effective
selection. A change that was accepted and then superseded has already
been published. Repeating it could undo a later decision.

[Follow the accepted selection into a target](checkout.md).
