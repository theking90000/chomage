# Can the team use any private Git host?

[Design](../../README.md) / [Infrastructure example](README.md) / [Git publication](git.md)

The operator wants the freedom to move the repository without changing
the installation. Suppose the replacement host stores history and gives
a trusted account repository-wide write access. It cannot decide who may
change the DNS workload or appoint a new credential recipient.

## Keep the storage choice independent

```text
     Operator, editor or bot
                 |
          proposed change
                 v
     Owner of acceptance ---- exact accepted change ---> Git storage
                 |                                           |
           limits it cannot                      reader verifies selection
           grant to itself                                   |
                                                    target declarations
```

Where can the acceptance decision live?

| Arrangement | Who may publish? | What a reader has to trust |
|---|---|---|
| One trusted team | Every writer is entrusted with the full effective scope | The team's control of all accepted changes and history |
| Restricted publication service | The service owns the only ordinary broad writer credential. Other actors submit limited requests. | The service's decisions and protection against another path changing the accepted history |
| Independently verified selection | Storage can contain unaccepted proposals. A separate authority identifies the exact permitted content. | The binding between selection, contents, target, limits and current authority |

These are alternative arrangements. If a selected host already enforces
the necessary distinction, use its existing contract. If a trusted
service holds repository-wide power, include it among the actors capable
of changing every affected installation. Calling its interface narrow
does not shrink the consequences of losing control over it.

## Two useful rejection tests

**The writer changes a permitted path.** A release file now selects a
different workload identity. A path filter alone cannot tell whether the
new release may use that identity. Check the [indirect effect](indirect-access.md).

**The host serves a previous selection.** It contains the right bytes
for an earlier, valid change. The reader needs independent evidence if
the team requires it to detect that rollback. See
[what old history can prove](history.md).

## What portability really costs

An author can work with ordinary Git and no provider-specific editor.
That goal leaves open where acceptance, current selection, confidentiality
and exclusive updates are enforced. If a host cannot limit reads to one
directory, assume its repository reader sees every reachable file and
revision. An encrypted declaration can keep its contents private from
a reader without opening authority. Its visible metadata remains exposed.
Keep material the reader cannot be trusted to see outside that scope.

A repository can remain the single place to express desired infrastructure
without being the sole authority able to establish every required fact.
Keep the [outside dependencies](repository-boundary.md) visible when
comparing hosts.

Now [put the repository inside the installation](self-hosting.md) and
remove the equipment that used to host it.
