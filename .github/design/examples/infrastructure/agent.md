# One feedback loop

[Design](../../README.md) / [Infrastructure example](README.md) / Agent behavior

An agent maintains a condition it can observe and influence. It has a
limited field of view. Its decision must be understandable from its
own contract, the evidence available now and the effect it would cause.

```text
         Desired condition
                  |
                  v
             Compare <----- fresh observation -----+
                  |                                |
                  | justified difference           |
                  v                                |
       Recheck, then correct -------------> Environment
```

## Describe the smallest useful behavior

Consider a published address for `notes.example.test`. The owner of that
record can answer the following questions without knowing how the app was
installed.

| Question | Answer in this example |
|---|---|
| Which effect? | The managed address set of one name in one verified zone. |
| Which intent? | A current publication request for a specific endpoint. |
| Which observation? | The endpoint owner's current address and the provider's actual record set. |
| What may change? | Only the owned addresses covered by the request and writer's authority. |
| What proves success? | A fresh read shows the intended addresses on the same record. |
| What would justify removal? | Confirmed withdrawal, proof of ownership and current permission to remove this effect. |

An endpoint can exist before the record. A matching record can predate
the agent. Equality is evidence about the value. The agent still needs
independent evidence of ownership before editing or withdrawing it.

## Decide from what is known

| Evidence at the decision point | Behavior |
|---|---|
| The owned condition matches | Make no write, including a status refresh. |
| A specific difference is safe to correct | Recheck the target, intent, ownership, permissions and dependencies. Change only that difference and observe again. |
| A known constraint prevents the change | Report the constraint and what could remove it. |
| Evidence is missing, stale or contradictory | Withhold changes that need it. Name the missing observation. Enforce any independently established limit. |
| An operation failed or its reply was lost | Surface the failure. Read the actual target before considering another attempt. |

These are observable behaviors. An existing tool may implement them using
its own scheduling and reporting conventions. An [expired permission](expiry.md)
can still require enforcement while its source is unavailable.

## Explain progress

A change can make another observation useful immediately. A quiet pass
can still have unresolved conditions. When only an external event could
help, expose that dependency and release the turn. Wakeups can be lost,
duplicated or reordered. A fresh observation remains decisive.

An agent that waits for a peer must leave the peer free to run. Continue
independent work. If two owners keep correcting the same field in
opposite directions, fix the ownership boundary. If a cycle has no first
observable input, identify the missing independent fact.

The [environment](environment.md) explains what the agent can rely on.
[Composition](composition.md) explains how several loops can maintain a
larger condition together.
