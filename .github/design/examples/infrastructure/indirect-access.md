# Who can cause an effect indirectly?

[Design](../../README.md) / [Infrastructure example](README.md) / Trust boundaries

A writer can cause a change without holding the credential used to make
it. This is often the entire purpose of delegation. The question is
whether the writer can direct a change outside the approved scope.

## Trace the writer's reach

```text
  Writer controls a field
            |
            v
  Trusted agent interprets the field
            |
            v
  Agent uses its own credential
            |
            v
  External system accepts the operation
```

Start at the final effect and work backwards. Include everyone who can
replace the executable, alter a binding, select a destination, influence
the trusted revision or use the agent's identity.

| The writer can change | Consequence to check | Boundary to protect |
|---|---|---|
| A DNS name or provider reference | The writer can direct a zone update | Limit the actual zone and names reachable through that request |
| The image of a workload holding a secret | Replacement code can read or transmit that secret | Treat code selection as access to the workload's credentials |
| A credential recipient | Future submissions can be sealed to the writer | Authenticate the recipient binding independently of the edit |
| An SSH address and its trusted host key | A substituted host can become the apparent target | Verify the target against an independent assignment |
| A workload's service account | New code can exercise that account's permissions | Protect workload admission and identity assignment together |
| A controller's input selector | A previously excluded request can enter its scope | Protect the selection rule along with the source |

## A useful counterexample

The release bot may publish a new image of `notes`. Its Git credential
cannot read the application's database password. If the bot can select
arbitrary code that receives the password, its effective influence still
includes disclosure. Hiding encrypted records from the bot leaves this
path open.

A workable arrangement restricts releases to independently approved
artifacts and limits who can change the binding, workload privileges and
approval source. If that assurance is unavailable, entrust the publisher
with the full effective scope or withhold the release. A check inside a
process cannot confine someone who can replace that process.

## Assess a new composition

For each direction of influence, give one example that must succeed and
one nearby example that must fail. Name the actor that prevents the second
effect. If that actor depends solely on a fact the requester can rewrite,
the boundary has not been established.

Compare [a team and a limited release bot](writers.md).
See [Git publication](git.md), [identity](identity.md) and
[the conditions on a change](permission.md).
