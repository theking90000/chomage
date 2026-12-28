# Git

`git-publish` and `chomage-k8s` read committed YAML from a local repository (`-dir`, default `.`).
`-commit` pins a hash or follows a reference (default `HEAD`) on each pass.
After a complete read, the [publisher](../packages/publish) removes missing declarations owned by that repository path.
