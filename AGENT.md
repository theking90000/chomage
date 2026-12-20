# Working on Chomage

Chomage manages personal infrastructure. A user writes ordinary YAML, commits it and runs `chomage`. They must be able to recover from a replacement computer with a trusted private checkout and one master password.

This repository contains the reusable product. A private instance such as `chomage-lab` contains declarations and encrypted recovery material. Flux reads its `main` branch directly. Require no generated branch, Kustomize files or special directory layout.

## Design from first principles

- Start with the user's action and the result they should observe. Identify the minimum facts they must supply. Derive the rest.
- Give each responsibility one owner and each field one writer. Share decisions across the CLI and controllers. Separate processes when privileges or lifecycles require it.
- Keep it simple. Use native Kubernetes, Flux, Helm, Talos and WireGuard behavior first. Reuse or simplify existing Go packages before adding abstractions, flags or services.
- Apply one rule across applications and instances. Remove obsolete paths when replacing them. Assume no backward compatibility requirement unless requested. Preserve data and recovery guarantees. Call out breaking changes.

## Model intent as resources

**Git holds intent. Live systems supply observations.** A property belongs on its owner. An independent entity or relationship gets a named resource. A `Registry` can serve many Applications. A `Permission` can change without changing an Application.

Identify `chomage.dev/v1` documents by `kind` and `metadata.name`. Read `spec` from recursive `*.yaml` files, including `---` streams. Paths and document order carry no meaning. Keep status, discovery results and execution history out of Git.

For each resource change, trace one example through the [loader](configuration/intent/), [CRD](applications/chomage/crds/), [editors](configuration/editor/), [grants and admission](integrations/flux/resources/) and its reconciler. Update the [resource reference](docs/resources/README.md) and [ownership matrix](docs/ownership.md) when the contract changes.

## Reconcile from observed state

`load and validate → observe → compare → plan → apply authorized differences → verify → report`

- Events trigger observation. Drift determines work. Plan and apply share the same decisions. A converged second pass writes nothing.
- Distinguish absent, present and unknown. On interruption or timeout, read again before retrying. If identity, ownership or state is uncertain, stop the affected operation and explain what evidence is missing.
- Reconcile removals as well as additions. Delete only verified, owned children after valid intent makes them obsolete. Guard writes against concurrent changes.
- Reconciliation never edits Git or generates missing credentials. Report what needs an explicit edit or privileged bootstrap.

## Respect authority

| Owner | Responsibility |
|---|---|
| [Bootstrap CLI](infrastructure/bootstrap/) | Recover without a working cluster. Verify committed `main`, machines and trust. Provision Talos, networking, Flux, platform identities, privileged grants and admission. |
| [Flux](docs/gitops.md) | Fetch Git and OCI sources in `chomage-sync`. Apply CRDs without pruning, then platform components and declarations. Install HelmReleases with scoped identities. |
| [Operator](applications/chomage/operator/) | Reconcile ordinary Applications into HelmReleases in `chomage-apps`. Report Network and Permission status. Only bootstrap changes Talos interfaces. |
| Provisioner | Prepare each ordinary application's namespace, accounts, installer binding and approved pull credentials. Retain the namespace after uninstall. An app using a trusted Registry needs no bootstrap run. |
| [Editor](applications/chomage/editor/) | Authenticate the caller and authorize each Git operation through Kubernetes SubjectAccessReview. Use the same transaction and [Git publication](integrations/gitaccess/) code as the CLI. |

Enforce boundaries with service accounts, RBAC and admission. [Permission](docs/resources/permission.md) controls editor access. [KubernetesAccess](docs/resources/kubernetes-access.md) controls direct client access. Both sync as ordinary resources. Only bootstrap applies or revokes the underlying grants.

Keep platform placement and installers in the [inventory](integrations/flux/resources/platform.go). Operator workloads run in `chomage-system`. Only `chomage-editor` receives `git-writer`. Keep Flux's `git-reader` and the CLI's `git-bootstrap` separate. Keep master material and Talos admin credentials outside the cluster. Never expose plaintext secrets in Git, logs, errors, fixtures or chat.

## Edit explicitly

Move from one consistent commit to another. Validate the entire proposed collection, including references. Change dependent resources and Keys together. Preserve comments, unrelated documents, local edits and unchanged ciphertext. Show the exact CLI diff before approval. Publish once against the reviewed revision. No diff means no prompt or commit.

`chomage init` creates recovery material without a platform pin. Editing the selected private Registry with `chomage create registry` can propose the first missing `Application/chomage`. Preserve existing pins. Bootstrap seeds the bundle digest. Only explicit self-update delegation lets the operator advance it to the Git selection.

## Work efficiently

- Use English throughout. For design questions, discuss before editing. For implementation, follow one real path, batch independent reads and reuse established procedures. Work autonomously within scope. Delegate only when requested and useful.
- Keep changes focused. Preserve unrelated work. Leave `background` alone and `server-setup` read-only. Review the diff and commit coherent changes. Report the result, checks and remaining uncertainty briefly.
- **Keep the entire local test suite around 10 seconds.** Never add tests just to raise coverage. Protect meaningful behavior, such as refusing to delete on an uncertain read. Run only useful checks for the change. A focused Go test or one affected build (`make build`, `make operator`, `make editor`) often suffices.
- No VM tests, live experiments or manual CI runs unless requested. Check automatic workflow effects before pushing. Distinguish permission to push, promote, change an instance and operate a cluster. Stay off production. Never erase a machine without explicit approval for the verified host and disk.

## Procedures

[Diagnose convergence](docs/operations/diagnose-convergence.md) · [Reset a dedicated lab platform](docs/operations/reset-platform.md) · [Publish and promote a release](docs/operations/publish-release.md) · [Recover an instance](docs/recovery.md)
