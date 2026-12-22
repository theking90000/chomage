# Publish and promote Chomage

A push to `main` can publish a candidate. Promotion assigns a stable version to the verified bundle. Each instance selects its own release.

| Tag | What it identifies |
| --- | --- |
| `main` | Latest verified development bundle |
| `sha-<commit>` | Bundle published for a particular build |
| `X.Y.Z` | Stable release eligible for initial discovery |

Each Application describes its images and their Go dependencies in `applications/<name>/build.py`. The [editor](../applications/editor/build.py), for example, builds both a service and a controller. Local `make <component>` targets and CI read the same recipes with Python 3.

When adding a local Go dependency to a component, include it in its recipe. The [build helpers](builds.py) supply the dependencies common to controllers and the `INSTANCE_PACKAGES` used by components that validate a complete instance. The [image build](images.py) includes the packages shared by all components and checks out only the selected inputs for each binary.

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
