# Verify Chomage

Run these checks from the product checkout. Use the [resource reference](../docs/resources/README.md) when writing a real instance. The [offline fixture](fixtures/offline/) contains historical, unkeyed declarations and synthetic observations.

```sh
make build operator
bin/chomage --config tests/fixtures/offline/chomage.yaml --validate
bin/chomage --config tests/fixtures/offline/chomage.yaml --offline tests/fixtures/offline/observed.json --json
python3 tests/init_recovery.py
```

The simulation should report convergence without contacting a host. The [recovery check](init_recovery.py) initializes a disposable repository, clones it into a fresh environment and recovers the same public identities with one password. It also checks wrong passwords, substituted credentials and mixed resource streams.

## Focused checks

| Question | Run | Evidence |
| --- | --- | --- |
| Can a changed checkout or retired identity slip through? | `go test ./configuration/... ./infrastructure/bootstrap/instance ./integrations/gitaccess ./infrastructure/bootstrap/editor ./infrastructure/bootstrap/reconcile` | Resource validation, reviewed edits, exact revision and membership comparisons |
| Can a run resume safely? | `go test ./infrastructure/bootstrap/installation ./infrastructure/machines/commission ./infrastructure/machines/peering` | Authenticated evidence requirements, interrupted operations, one-shot commissioning, worker admission and simultaneous peer edits using synthetic fixtures |
| Can peers exchange traffic? | `make wireguard-test` | [Isolated WireGuard packet checks](wireguard/packets_test.go) over UDP loopback, including source changes and spoofed addresses |
| Can the controllers recover from drift? | `go test ./applications/core/operator ./applications/core/access ./applications/networking/operator ./applications/editor/controller ./integrations/flux/...` | Dependency changes, protected updates, ownership conflicts and converged reruns with simulated observations |
| What does Kubernetes enforce? | `bash tests/local_api.sh` | A disposable API server and etcd check CRD upgrades, admission, role transitions with synthetic revisions and Flux status |

The packet and API checks need Linux user namespaces and Bubblewrap. The [API script](local_api.sh) lists the required public binaries and checks their digests. Its optional `--download` flag populates the cache.

## Limits

Local checks cannot verify provider access, a Debian boot or disk installation, Talos rollback, external routing or a Flux rollout. See [diagnosis](../docs/cli/diagnose.md) for checks on an instance you’re authorized to inspect.

[Reset a dedicated lab platform](reset-platform.md) covers an explicitly authorized clean reinstall. It is destructive and separate from the local checks.
