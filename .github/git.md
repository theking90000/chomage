# Git

[Git](../packages/git/git.go) reads one commit from a branch.
The [publisher](../packages/publish) keeps the resources it owns equal
to the declarations in that commit.

```text
Git commit ---> tracked files ---> publish ---> Resources
                                      ^             |
                                      +-------------+
```

The publisher selects regular `.yaml` and `.yml` files anywhere in the
commit and decodes every document. Group, kind and name identify an
object. Moving a declaration between files preserves it.

| Declared | Actual | Action |
|---|---|---|
| Yes | Missing | Create |
| Yes | Owned and different | Update |
| Yes | Owned and matching | Do nothing |
| No | Owned | Delete |

**Deleting the last file publishes an empty set.** A failed read,
invalid declaration, missing definition or incomplete inventory scan
prevents deletion.

## Composition

```go
compose.Group{
    machine.New(),
    network.New(),
    credentials.New(),
    &git.Reconciler{
        Name: "infra", URL: "https://git.example.org/infra.git",
        Branch: "main", Auth: readAccess,
    },
}
```

Each subsystem owns its definitions. [Resources](../packages/resources/README.md)
supplies API access. The distribution supplies Git access and a unique,
stable DNS label for each publisher. Every pass checks the branch and
the live inventory. The host schedules fresh rounds after convergence.

The [native child](../packages/git/cmd/git-publish/main.go) accepts
`-name`, `-repo` and `-branch`. Supply a Git repository path or HTTPS URL.
For private HTTPS, mount a JSON file with `username` and `password` and
pass its path with `-auth-file`. Seal [Credentials](credentials.md)
before committing them. Git needs no age key.

## Ownership

The publisher records its name in the `chomage.dev/publisher` annotation.
It leaves foreign and unmanaged objects untouched. A name collision
blocks publication.

Once the desired objects match, the publisher lists metadata across
listable, patchable inventory-wide kinds. It deletes only omitted
objects it owns, using UID and resource version preconditions. A
subsequent pass verifies removal. Deleting a Machine declaration leaves
the host untouched.
