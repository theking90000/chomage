# Git

`git-publish` and `chomage-k8s` read committed YAML from a local repository (`-dir`, default `.`).
`-commit` pins a hash or follows a reference (default `HEAD`) on each pass.

Git gives the [publisher](../packages/publish) the complete list of declarations.
The publisher synchronizes all inventory-wide custom resources in the dedicated Resources API supplied by the environment.
It creates missing declarations, updates differences and deletes omissions, including the last declaration.
A failed read leaves the inventory intact. Each subsystem maintains its own resource definitions.
