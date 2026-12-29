# Auto Updater

See the [operator guide](../../docs/applications/auto-updater.md) for setup,
policy examples and verification. Auto Updater reconciles at startup and waits
up to a minute between runs. It watches Packages, Repositories and its own
Flux ImageRepositories and ImagePolicies. A change wakes the updater early.
Each run reads current Kubernetes state, so missed events are safe. The
updater uses the Git Editor HTTP API only for candidate changes.

Run from the repository root with Go, Docker and Helm installed.

```sh
go test ./applications/auto-updater/... ./cmd/chomage ./packages/flux
docker build -t auto-updater:test -f applications/auto-updater/Dockerfile .
helm lint applications/auto-updater/chart --set image=auto-updater:test
helm template auto-updater applications/auto-updater/chart \
  --namespace chomage-system --set image=auto-updater:test \
  --set policies.rolling.tag=main,policies.rolling.interval=1h
```

[CI](../../.github/ci/README.md) discovers the application, builds both target
architectures and sets the chart's image digest. Use a disposable GitSync
branch and a test registry for integration testing. Advance a moving tag,
verify one digest commit, then remove the policy annotation and check that
the two owned Flux resources disappear.
