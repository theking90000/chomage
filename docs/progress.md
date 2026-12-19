# Verification guide

Run these checks from the product checkout. Use the [resource reference](resources/README.md) when writing a real instance. The [offline fixture](../tests/fixtures/offline/) contains historical, unkeyed declarations and synthetic observations.

```sh
make build operator
bin/chomage --config tests/fixtures/offline/chomage.yaml --validate
bin/chomage --config tests/fixtures/offline/chomage.yaml --offline tests/fixtures/offline/observed.json --json
python3 tests/init_recovery.py
```

The simulation should report convergence without contacting a host. The [recovery check](../tests/init_recovery.py) initializes a disposable repository, clones it into a fresh environment and recovers the same public identities with one password. It also checks wrong passwords, substituted credentials and mixed resource streams.

## Focused checks

| Question | Run | Evidence |
| --- | --- | --- |
| Can a changed checkout or retired identity slip through? | `go test ./configuration/intent ./integrations/gitaccess ./infrastructure/bootstrap/editor ./infrastructure/bootstrap/reconcile` | Resource validation, reviewed edits, exact revision and membership comparisons |
| Can a run resume safely? | `go test ./infrastructure/bootstrap/installation ./infrastructure/machines/commission ./infrastructure/machines/peering` | Authenticated evidence requirements, interrupted operations, one-shot commissioning, worker admission and simultaneous peer edits using synthetic fixtures |
| Can peers exchange traffic? | `make wireguard-test` | [Isolated WireGuard packet checks](../tests/wireguard/packets_test.go) over UDP loopback, including source changes and spoofed addresses |
| Can the controllers recover from drift? | `go test ./applications/chomage/operator/... ./integrations/flux/...` | Dependency changes, protected updates, ownership conflicts and converged reruns with simulated observations |
| What does Kubernetes enforce? | `bash tests/local_api.sh` | A disposable API server and etcd check CRD upgrades, admission, role transitions and isolated repository access with synthetic revisions and Flux status |

The packet and API checks need Linux user namespaces and Bubblewrap. The [API script](../tests/local_api.sh) lists the required public binaries and checks their digests. Its optional `--download` flag populates the cache.

## Limits

Local checks cannot verify a provider's SSH or Git access, a Debian boot or disk handoff, real Talos rollback, external routing, or a Flux and Helm rollout. For an authorized live check, use a trusted checkout and `chomage --plan -v`. Confirm the identities and inspect the first failing dependency. After an authorized change, verify the live result and check that another plan has no work. See [recovery](recovery.md) and [ownership](ownership.md).
