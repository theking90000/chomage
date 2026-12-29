# Adding a Chomage package

Use this checklist when adding a deployable application. Replace `<name>` with
the package name. Start by describing what an operator declares, what the
application can change, and how the operator can verify the result.

## 1. Keep the application self-contained

Put new application code under `applications/<name>/`. Keep its resource
definitions, validation, reconciliation logic and tests together. Keep the
executable entry point small.

- Document the inputs, credentials and permissions the application needs.
- Use the [Base contract](../base/base.go) for reconciliation. Read fresh
  state, apply only authorized changes and verify them. A second pass at
  convergence should perform no writes.
- Test invalid declarations, missing permissions, drift and recovery after
  an interrupted write. Define what happens when a declaration is removed.

## 2. Package it with Docker and Helm

Keep the Dockerfile and Helm chart beside the application. The earlier Git
editor is a packaging reference. This checkout keeps the Go editor library
in [packages/git/editor](../packages/git/editor). To inspect the historical
packaging, run these commands from the repository root.

```sh
git show 8854aab^:applications/editor/Dockerfile
git ls-tree -r --name-only 8854aab^ applications/editor/chart
```

- Build the executable for the target platform. Use a pinned runtime image,
  include only required dependencies and run as a non-root user.
- Document the Docker build context. For a repository-root build, check
  [.dockerignore](../.dockerignore) so the required sources reach Docker.
- Add `chart/Chart.yaml`, `chart/values.yaml` and `chart/templates/`. Expose the
  image and configuration through values. Reference existing Secrets by name.
  Grant the workload only the permissions it needs.
- Document who installs and maintains any required resource definitions.
  Verify the rendered image, service account and permissions before release.

## 3. Integrate with cmd/chomage

Keep CLI integration and resource creation helpers **only in**
[cmd/chomage](../cmd/chomage/). Follow the existing `machine add` flow in
[main.go](../cmd/chomage/main.go) and [cluster.go](../cmd/chomage/cluster.go).

1. Add `chomage <name> add` to help, accepted actions and dispatch.
2. Add a focused wizard helper for prompts, defaults and translating answers
   into a declaration. Reuse package validation so the CLI and reconciler
   agree. Request identity access only when the operation needs it.
3. Stage the declaration through the existing editor session. Reuse the
   review, confirmation and local commit flow. Show the resource kind and name.
4. Test interactive and piped input, cancellation, duplicate names and invalid
   values. Verify that declining confirmation leaves the checkout unchanged.

## 4. Document and verify

**`docs/` is exclusively for end-user documentation.** Keep contributor guides
and internal design notes in `.github/`.

Register the application guide in the Applications section of
[`website/src/lib/docs.ts`](../website/src/lib/docs.ts) and link it from
[the applications overview](../docs/applications/README.md). Verify that
the sidebar and overview both open the published guide.

Keep build, packaging and test instructions in `applications/<name>/README.md`.

In `docs/`, explain how users install, configure, troubleshoot and remove the
application. For each new resource, link a reference under `docs/resources/`
from the documentation index. Show the CLI command alongside the equivalent
YAML, explain required fields and defaults, and describe how to verify success.

Run from the repository root with the actual application name.

```sh
app='applications/<name>'
go test "./$app/..." ./cmd/chomage
helm lint "$app/chart"
helm template smoke "$app/chart"
```

Build the image using the documented context. In a disposable environment,
install the chart, create the example through the CLI, inspect the Git diff
and verify the application converges. Repeat with an unchanged declaration.
