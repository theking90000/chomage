# Can a valid change pass a broken declaration?

[Design](../../README.md) / [Infrastructure example](README.md) / [Publication](publication.md)

An accepted revision contains an update to `notes` and an unreadable
document belonging to another application. The operator expects the
working application to keep progressing. The publisher must also avoid
treating missing input as withdrawal.

## When the answer is yes

Suppose an independently protected assignment already confines each
source to separate effects. The publisher can identify that confinement
before opening the broken document. Neither application can replace
the other's inputs or determine the other's authority.

```text
     Same source revision
             |
             +--> notes scope ------> valid selection ----> update notes
             |
             +--> inventory scope --> unreadable input ---> no new selection
```

Verify completeness within each required scope. The inventory owner
reports the failed input, preserves any still-valid selection under its
own rules and withholds cleanup inferred from the incomplete comparison.
Independent expiration and revocation still apply.

## When the answer changes

Imagine one unrestricted directory with arbitrary declarations. An
unreadable file could also name the `notes` release. The reader can no
longer establish a unique selection by ignoring it.

```text
     valid file -------> notes 1.4.1 -----+
                                          +--> unique choice unknown
     broken file ------> could also select notes
```

A filename, directory or namespace can establish a boundary only if the
owner can enforce it for every affected field and external effect.
Two namespaced objects might both direct writes to the same external
record. A shared values file might change two releases at once.

## What about a missing kind?

A syntactically valid request whose kind is still unavailable can have
an independently established destination and effect. The separate
[definition request](definitions.md) can then proceed. If the unreadable
document could change the choice of definition itself, the assumption
fails. Report precisely which comparison cannot be made.

## Move a declaration between scopes

A rename can appear as an addition to one publisher and a deletion to
another. Verify that the effect has actually changed owners before
either writer acts. An authorized [handover](handover.md) preserves the
existing object. An ordinary delete followed by recreation may destroy
the very state being transferred.

Independent progress is a property of the chosen boundaries. It cannot
be obtained by silently ignoring a failed read.
