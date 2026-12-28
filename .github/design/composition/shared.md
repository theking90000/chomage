# Does one outcome require a single writer?

[Design](../README.md) / [Composition](README.md)

A library must keep a manual available while **any** team needs it.
Research and Support both need edition A. Research finishes first.

```text
     Research ---- finished ----> remove A?
     Support  ---- still using -> keep A?
```

Giving each team the ability to delete the shared copy cannot enforce
the promise. That alone says little about how the solution should run.

## Can the existing store do the work?

Suppose the store lets each team maintain its own independent hold.
Keeping any hold prevents deletion. A team's access allows it to
release only its own hold. The store enforces this at removal.

```text
     Research ---> hold R ----+
                              +---> store retains A while R or S holds
     Support  ---> hold S ----+
```

No team needs the other's inventory. The store already owns the
combined retention rule. No additional program has to enumerate all
readers every time one of them leaves.

## A different store offers only a delete operation

A trusted owner could observe the requirements and decide when removal
is safe. What if it can observe Research but Support is unavailable?

| Research | Support | What is established? |
|---|---|---|
| Needs A | Any answer | Retention is required. |
| Finished | Needs A | Retention is required. |
| Finished | Finished | These teams no longer require A. |
| Finished | Unknown | The owner cannot establish that retention may end. |

Even the third row requires proof that these are all relevant teams.
Between the check and deletion a new team could start relying on A.
A safe arrangement must couple acceptance of a new hold to the actual
availability and removal of the copy. A protected list by itself cannot
supply that guarantee.

## What is actually shared?

Each team owns a separate decision. The store or its replacement owns
the effect of their combination on the copy. The composition can have
many active writers and still leave one clear answer to “who can remove
A?” It can also have one process that makes the wrong decision because
its view of the teams is incomplete.

Compare [outstanding readers](readers.md) with
[an interaction that can disappear](connections.md).
