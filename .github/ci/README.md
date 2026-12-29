# CI and publishing

[CI](../workflows/ci.yml) discovers Go commands one directory below
`cmd/`, `distribution/` and `applications/`. Use a unique lowercase name
with hyphens between words. `make build` builds the commands locally.
A command without a Dockerfile participates in builds, tests and vet.

## Add a deployable application

The [Git Editor](../git.md#git-editor) illustrates the file layout.

- `applications/git-editor/main.go` with its Go imports and embedded assets.
- `applications/git-editor/Dockerfile` accepting `SOURCE=prebuilt`. CI supplies
  `amd64/git-editor` and `arm64/git-editor` in the build context. Copy the
  binary for `TARGETARCH` with executable permissions, as in the
  [operator Dockerfile](../../distribution/chomage-operator/Dockerfile).
- Optionally, `applications/git-editor/chart/Chart.yaml` naming the chart
  `git-editor`. The chart reads its digest-pinned image from the
  top-level `image` value. Both artifacts use the directory name with any
  leading `chomage-` removed. CI publishes them under `charts/` and `images/`
  respectively.

A pull request checks the selected images on both Linux architectures.
A push to main publishes them after checks pass. The workflow pins each
chart to the image it just published and reports the chart manifest digest
for `Package.spec.digest`. Updating an installation remains an explicit Git edit.

## Check the selection

Run `go run ./.github/ci` to see every target. Pass the absolute path of
a second clean Git worktree to compare its HEAD with the current HEAD.
Run `go test ./.github/ci` to exercise selection with disposable Git trees.

The selector checks source files and embedded assets in both revisions
using `go list -deps`. Native and static Linux builds can have different
imports. A changed input reaches every command that imports it transitively.
Tests and vet still cover the whole module. Module metadata and shared
build configuration changes select all targets.

Pull requests compare with their base commit. Main pushes are serialized.
The most recent completed main push provides a common baseline only if
it succeeded and is an ancestor. Otherwise CI rebuilds everything so a
failed publication is retried, including after several pushes.

For now, a chart-only change rebuilds its own image. Reuse an earlier
image only once the workflow can verify its published digest. Consider
per-application release baselines if rebuilding all targets after a failed
release becomes expensive.
