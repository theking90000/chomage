# Publish and promote Chomage

A push to `main` can publish a candidate. Promotion assigns a stable version to the verified bundle. Each instance selects its own release.

| Tag | What it identifies |
| --- | --- |
| `main` | Latest verified development bundle |
| `sha-<commit>` | Bundle published for a particular build |
| `X.Y.Z` | Stable release eligible for initial discovery |

Each Application selected for the platform describes its images and their Go dependencies in `applications/<name>/build.py`. The [editor](../applications/editor/build.py), for example, builds both a service and a controller. Local `make <component>` targets and CI read the same recipes with Python 3.

When adding a local Go dependency to a component, include it in its recipe. The [build helpers](builds.py) supply the dependencies common to controllers and the `INSTANCE_PACKAGES` used by components that validate a complete instance. The [image build](images.py) includes the packages shared by all components and checks out only the selected inputs for each binary.

## Publish an independent Application

The [independent package workflow](workflows/charts.yml) discovers `applications/*/release.json`. Publishing makes a chart available. An instance installs it by declaring an [Application](../docs/resources/core/application.md) from an approved [Registry](../docs/resources/core/registry.md). Leave the platform distribution and its build recipes unchanged.

Use an empty object `{}` for a chart-only package such as [HTTP](../applications/http/release.json). The name and exact version come from `chart/Chart.yaml`. The chart name must match the directory, use lowercase letters, digits and single hyphens, begin with a letter and fit in 48 characters. Platform component names and the selector `all` are reserved. A design or a chart without a release file stays out of the workflow.

For images built with the chart, map each top-level values key to a build file inside the Application. This example builds two images.

```json
{
  "images": {
    "image": "Containerfile",
    "worker": "worker/Containerfile"
  }
}
```

- The build context is the Application directory. Use regular files, digest-pinned bases, locked dependencies and a build that supports Linux amd64 and arm64 from an amd64 builder. Keep any already-published upstream image pinned directly in the chart.
- Render each built image as `repository@digest` from its values map. For instance, use `{{ printf "%s@%s" .Values.image.repository .Values.image.digest | quote }}`. Packaging writes the defaults to a temporary chart, then lints and renders its archive. The default render must use every declared image.
- The chart goes to `charts/<name>`. The `image` key goes to `images/<name>` and other keys to `images/<name>/<key>`. All destinations use the repository prefix and chart version. Do not put credentials in the build context.
- An optional `chart-tests/check.py` runs from the copied Application directory on the test runner. Packages requiring a restricted context can stage it with a local `build_image.py --stage-only <directory>`, placing their build files under `applications/<name>/` in that context. The [dashboard](../applications/dashboard/build_image.py) uses this for its existing platform dependencies.

### Go Applications

Keep `go.mod`, the generated `go.sum`, source, tests and image build files in the Application directory. Use released public dependencies. Avoid local replacements and imports of other controllers’ internals. You need no registration in the root module, platform recipes or a parent workspace. Chart-only packages can omit Go entirely.

Run these commands from the module directory.

```sh
GOWORK=off go build -mod=readonly ./...
GOWORK=off go test -mod=readonly ./...
```

The check job detects `go.mod`, selects its Go version and checks a temporary copy outside the checkout with workspace mode disabled. It rejects filesystem replacements even if they happen to resolve locally. It runs in parallel with the image and chart build on a separate runner. Publication requires both jobs to succeed.

Put structural validation in the CRDs and keep domain decisions in the reconciler. The [offline validator](../docs/cli/validate.md#resources-supplied-by-an-application) and editor consume schemas without compiling the Application.

### Check a standalone copy

Use Python 3.11 or later with PyYAML and Helm 3.19. Image packages also need yq 4 and a Docker Buildx builder with the [OCI exporter](https://docs.docker.com/build/exporters/oci-docker/). The HTTP chart checks use Node.js 22 or later. Run package code in a clean environment without publishing credentials.

Copy `http/` and the [build script](packages.py) to a clean directory and run the following commands there.

```sh
work=$(mktemp -d)
python3 packages.py check ./http
python3 packages.py build ./http "$work/release" --registry registry.example.org/community
helm show chart "$work/release/"*.tgz
```

The same command builds an image package from its own directory. The output contains the pinned chart archive and one OCI layout per built image in `images/<key>/`. The command never pushes. A separate publisher can copy each image with `skopeo copy --all --preserve-digests` and upload the chart with Helm after checking the destination versions. Verify the pulled copies before recommending an installation.

### Authorize a release

A push to `main` checks changed packages. A `v*` tag or a manual dispatch selects all automatic packages. Set `"manualOnly": true` to require an explicit name on dispatch, as in the [dashboard release](../applications/dashboard/release.json). Use this command only for an authorized HTTP release.

```sh
gh workflow run charts.yml --ref main -f chart=http
```

The [publisher](workflows/package.yml) checks out the same revision on a fresh runner and derives the destinations again. Only that job gets package write access. It checks image digests, architecture and labels, pulls the versioned images back, then publishes and verifies the chart. The summary records the OCI digests.

Keep this workflow the sole writer for these package paths. It serializes publication per package. Registry lookups and tag creation are separate operations. It stops on an uncertain lookup or a version collision. Rerunning after an interruption reuses matching content, ignoring only archive metadata when comparing chart files. Choose a new chart version after any content change. Buildx normalizes timestamps and omits the time-dependent provenance attestation from the image index for repeatable digests. The build itself must also be reproducible.

Run `python3 .github/test_packages.py` from the repository root for offline planner, standalone Go, packaging and retry checks.

## Publish a candidate

Check [VERSION](../distribution/VERSION). Multiple candidates may share a version. Choose a new `X.Y.Z` before building a replacement for an already promoted version.

```sh
git status --short --branch
commit=$(git rev-parse main)
git push origin main
gh run list --workflow ci.yml --event push --commit "$commit"
```

Open the matching [automatic build](workflows/ci.yml) with `gh run view "$run_id" --web`. If the run has yet to appear, repeat the lookup. Check the plan and job summaries.

- Unchanged platform inputs reuse the verified bundle. The CLI build is independent.
- For changed inputs, check both image architectures, rendered charts and the verified bundle. Record the **bundle** digest and version under `ghcr.io/theking90000/chomage/releases/chomage`. Image and chart digests identify individual components.
- A newer push can move the `main` tag. Always use the recorded digest for promotion.

## Promote only on explicit request

Set `digest` to the verified `sha256:…` and `version` to the version recorded in that bundle.

```sh
gh workflow run release.yml --ref main -f digest="${digest:?}" -f version="${version:?}"
gh run list --workflow release.yml --event workflow_dispatch --branch main
```

Verify the matching [promotion](workflows/release.yml) succeeded and the stable tag resolves to the same digest in the job summary. Promotion reuses the artifact. A different digest requires a new stable version.

See [Update Chomage](../docs/cli/update-chomage.md) to adopt a release in an instance.
