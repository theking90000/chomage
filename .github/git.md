# Git

The [Git reconciler](../packages/git/git.go) keeps declarations in
[Resources](../packages/resources/README.md) aligned with one directory
on one Git branch.

```text
Branch tip ---> one committed tree ---> YAML declarations
                                                |
                                                v
                                       publish.Apply
                                          |      ^
                                 changes  |      | current objects
                                          v      |
                                         Resources
```

The distribution chooses the source and supplies Git access. Resources
supplies the API connection. For example, these siblings can share one
inventory.

```go
compose.Group{
    machine.New(),
    network.New(),
    credentials.New(),
    &git.Reconciler{
        Name: "infra", URL: "https://git.example.org/infra.git",
        Branch: "main", Directory: "inventory", Auth: readAccess,
    },
}
```

The first three reconcilers own their definitions. Git owns the declared
fields of the objects it publishes. A missing definition blocks that
kind until a later pass. The runner repeats the whole group while work
is pending. The host schedules fresh rounds to detect later commits and
drift.

## Reading a source

Each pass checks the branch, including when a previous commit is in
memory. HTTPS uses a shallow fetch without a worktree. An absolute local
repository path reads committed content, ignoring worktree edits.
Use `.` for the root. Git reads regular `.yaml` and `.yml` files
recursively and accepts multiple documents per file.

To use the [native child](../packages/git/cmd/git-publish/main.go),
build it with `go build -o git-publish ./packages/git/cmd/git-publish`.
The host runs the child with arguments such as
`-name infra -repo /srv/infra -branch main -dir inventory` and supplies
the Resources environment on each pass.

For private HTTPS, mount a JSON file with `username` and
`password` and pass its path with `-auth-file`. The child rereads the file
each pass. The repository URL must contain no credentials.

Seal [Credentials](credentials.md) before committing them. Git copies
the encrypted values unchanged. Only the reader needs an age identity.

## Publishing a declaration

The shared [publishing library](../packages/publish) accepts ordinary
inventory-wide objects. Supply `apiVersion`, `kind` and `metadata.name`.
Labels and annotations are optional. Omit server metadata and status.

Give each source a unique, stable DNS label as its name. The library
records that name in `chomage.dev/publisher`. It leaves objects with a
different or missing owner untouched. This marker coordinates writers.
The API controls access.

The library rejects malformed or duplicate declarations before writing.
It checks proposed changes with an API dry run. On objects it owns,
the source takes precedence for the fields it declares. The write
requires the observed resource version. A later pass verifies the
result. Each object is written independently, so interruption can leave
a partially published revision.

Removing a declaration stops managing it and leaves the object in place.
A failed source read makes no changes.
