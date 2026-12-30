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

## 2. Package it with Helm

For a standalone chart using an upstream image, pin the image digest in
`chart/values.yaml`. CI discovers the chart without a Dockerfile or Go
executable and publishes it directly. See [Metrics Server](../applications/metrics-server/README.md).

### Applications with a local image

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
[cmd/chomage](../cmd/chomage/). Follow the [Edge integration](../cmd/chomage/integration_edge.go).

1. Register the application for `chomage add <name>` in
   [integrations.go](../cmd/chomage/integrations.go).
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

Keep build, packaging and test instructions in `applications/<name>/README.md`.
Link to the user guide from there. Explain installation, configuration,
troubleshooting and removal in the user guide.

### Choose the guide layout

Link the guide from the [applications overview](../docs/applications/README.md)
and register it under `Applications` in [the website navigation](../website/src/lib/docs.ts).

- If the application owns no CRDs, register `"docs/applications/<name>.md"`.
  Link to the existing references for any resources the application consumes.
- If the application owns CRDs, put the guide in
  `docs/applications/<name>/README.md` and register `application("<name>")`.
  The guide heading becomes the application link. The website lists every
  other Markdown file in that directory beneath it.

When adding the first CRD, move the existing guide into the directory,
replace its navigation entry and update relative links. The guide keeps its
website URL. Follow the [website instructions](../website/README.md) for
redirects if a reference moves.

### Write one page per application CRD

For each kind the application installs, create
`docs/applications/<name>/<kind>.md` using a lowercase, hyphenated filename.
See the [Edge guide](../docs/applications/edge/README.md) and
[Edge CRD](../docs/applications/edge/edge.md).

1. Title the page `# <Kind> CRD`. Link back to the installation guide and
   to the CRD manifest in the application chart.
2. Show a minimal YAML declaration and the equivalent CLI command when
   available. Explain scope, required fields, defaults and validation.
3. Describe how to verify success, interpret status and diagnose failures.
4. Link each reference from the application guide and the
   [Resource API index](../docs/resources/README.md). Keep core resource
   references in `docs/resources/<api-group>/`.

### Verify the application and its documentation

Check that the application name opens the guide directly and that each
CRD has its own sidebar link, search result and sitemap entry. Follow the
[website verification steps](../website/README.md#verify-and-export).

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
