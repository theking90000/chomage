# Git Editor

See the [Git Editor guide](../../docs/applications/git-editor.md) for installation,
in-cluster access and HTTP examples.

Build from the repository root with
`docker build -f applications/git-editor/Dockerfile .`.
[CI](../../.github/ci/README.md) publishes `images/git-editor` and pins its digest in the
`charts/git-editor` chart.
