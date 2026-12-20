# Publish and promote Chomage

Treat candidate publication, stable promotion and an instance update as separate operations. Stop at the requested outcome.

## 1. Publish from the product repository

Check [VERSION](../../applications/chomage/VERSION). Multiple candidates may share a version. Choose a new `X.Y.Z` before building a replacement for an already promoted version.

```sh
git status --short --branch
commit=$(git rev-parse main)
git push origin main
gh run list --workflow ci.yml --event push --commit "$commit"
```

Open the matching [automatic build](../../.github/workflows/ci.yml) with `gh run view "$run_id" --web`. If the run has yet to appear, repeat the lookup. Check the plan and job summaries.

- Unchanged platform inputs reuse the verified bundle. The CLI build is independent.
- For changed inputs, check both image architectures, rendered charts and the verified bundle. Record the **bundle** digest and version under `ghcr.io/theking90000/chomage/releases/chomage`. Image and chart digests identify individual components.
- The commit tag is `sha-<build-commit>`. A newer push can supersede the moving `main` tag. Always use the recorded digest for promotion.

## 2. Promote only on explicit request

Set `digest` to the verified `sha256:…` and `version` to the version recorded in that bundle.

```sh
gh workflow run release.yml --ref main -f digest="${digest:?}" -f version="${version:?}"
gh run list --workflow release.yml --event workflow_dispatch --branch main
```

Verify the matching [promotion](../../.github/workflows/release.yml) succeeded and the stable tag resolves to the same digest in the job summary. Promotion reuses the artifact. A different digest requires a new stable version.

## 3. Adopt in a private instance

If the CLI changed, run `make build` in the product checkout and use its `bin/chomage`. In the trusted instance checkout, update `spec.version` and `spec.digest` together on [Application/chomage](../resources/application.md). For a missing first pin, `chomage create registry` can discover a stable version and publish the reviewed edit.

For a manual edit, run `chomage --validate` and `chomage recovery check`, review the exact diff, then commit and push only the intended change. Flux follows instance `main` automatically. With delegated self-update, that push can change the running platform. Manual updates and new privileges require bootstrap. [Verify convergence](diagnose-convergence.md).
