# Working on Chomage

Chomage is a personal infrastructure manager built around declarative resources, continuous reconciliation and recovery.
A user should be able to describe infrastructure in ordinary YAML, commit it and run `chomage`.
They should be able to recover on a replacement computer with a trusted private checkout and one master password.
Keep infrastructure complexity in the product. Ask the user only for meaningful intent.

- `chomage` contains the reusable CLI, controllers, charts and integrations. Keep instance-specific knowledge out.
- A private instance such as `chomage-lab` holds declarations and encrypted recovery material. Flux reads `main` directly without a generated branch, Kustomize files or special directory layout.

## Think from first principles

Before writing code, follow one user action through to its observable result.

1. What problem are we solving? Which fact or relationship matters, and who owns it?
2. What must the user supply? What can we derive or observe?
3. Which existing mechanism already solves this? What could we remove?

**Keep it simple.** Prefer one coherent behavior. Minimize configuration, dependencies and moving parts.
Use native Kubernetes, Flux, Helm, Talos and WireGuard mechanisms and established Go libraries.
Question earlier design decisions. A larger refactor is worthwhile when it substantially simplifies the result.

**Give each responsibility one owner.** Share decisions wherever callers overlap.
Introduce a separate process or controller only when lifecycle, authority or execution requirements justify it.
A new responsibility can often live in an existing package.

**Generalize from concrete needs.** Avoid per-application, provider and installation exceptions.
The editor understands resources and authorization. Adding a client should require no editor code.
Avoid speculative frameworks and options for hypothetical use cases.

## Model intent as resources

**Git holds desired state. Infrastructure supplies observations.** Start each feature by identifying what should be declared and what should reconcile it.

| If the fact is… | Represent it as… |
|---|---|
| A property of one resource | A field on its owner |
| An independently managed entity | A named resource such as `Machine`, `Registry` or `Application` |
| An independent relationship | A resource such as `ClusterMember`, `NetworkMember` or `Permission` |
| Observable from infrastructure | A live observation |
| Deterministically computable | A derived value |
| A reconciliation result | Status in the system that owns it |
| An implementation detail | Internal code |
| A credential | One encrypted [Key](docs/resources/key.md) |

Each document has `apiVersion: chomage.dev/v1`, `kind`, `metadata.name` and `spec`. Its identity is **kind plus name**.
Discover `*.yaml` recursively, including documents separated by `---`. Paths, order and wizard history carry no meaning.
Keep handwritten resources usable. Keep progress flags, discovery results and execution journals out of instance YAML.

For a resource change, trace one example through parsing, validation, CRD schema, editing, admission, permissions and reconciliation.
Keep YAML types, defaults and references consistent. Document the contract with one small example.
Privileged effects still follow the ordinary resource model. A `Permission` has a CRD, reconciliation and status even when only bootstrap can apply the grant.

## Reconcile from observed state

`load → validate → observe → compare → plan → apply authorized differences → verify → report status`

- Derive remaining work from intent and fresh observations. Events trigger a read. Differences justify action.
- Share planning decisions between plan and apply. Order dependent writes and batch independent reads.
- Handle creation, updates, drift and removal. A converged second pass writes nothing.
- Distinguish absent, present and unknown. Never infer a blank disk or empty etcd from an unreachable machine.
- After interruption or a timed-out write, observe the target before retrying. The write may have succeeded.
- Verify identity and ownership. Use conditional writes. Remove only owned children made obsolete by valid intent.
- If evidence is missing, stop the affected operation and explain how to obtain it safely.
- Reconciliation never edits Git or generates replacement credentials. Report what needs an explicit edit.

## Assign authority

**One authoritative writer per managed field.** Reserve bootstrap for work that needs its authority.
An ordinary Application using a trusted Registry and an established workload group needs only a Git change. Granting it editor access requires bootstrap.

| Owner | Responsibility |
|---|---|
| Bootstrap CLI | Verify committed `main`, machines and trust. Install and recover without a working cluster. Manage Talos networking, platform identities, workload namespaces and installers, privileged grants and admission. Retain namespaces after uninstall. |
| CLI editors | Prepare and publish explicit local resource transactions. |
| Flux | Fetch Git and OCI artifacts, sync schemas and declarations, and install HelmReleases with scoped identities. |
| Application controller | Derive and maintain each ordinary Application's HelmRelease and report status. |
| Updater | Observe approved Registries, report Registry and UpdatePolicy status and request authorized pin changes through the editor. |
| Permission controller | Compare declared grants with live Roles and bindings. Report differences. |
| Network controller | Share the [network plan](configuration/intent/network_plan.go) with the CLI and report status. Only the CLI verifies and changes Talos interfaces. |
| Editor service | Authenticate callers and publish authorized resource transactions against Git. |
| Kubernetes | Schedule workloads and maintain their lifecycle. |
| Talos | Manage the host OS and Kubernetes node services. |

Update the [ownership matrix](docs/ownership.md) when a responsibility moves. Distinguish implemented behavior from design goals.

## Edit Git explicitly

**Each successful transaction takes one consistent Git revision to another.**

- Share resource editing and Git publication between the CLI and service. Callers address objects. The editor locates the document and chooses placement for new resources.
- Validate the entire proposed collection. Create a managed NetworkMember and its Key together. Reject deleting a referenced Key unless the same transaction resolves its references.
- Preserve comments, unrelated documents, local edits and unchanged ciphertext. Publish one commit against the reviewed revision.
- CLI editors show the exact combined diff before approval. Preserve the user's work on rejection. No diff means no prompt or commit.

`chomage --validate` checks local configuration offline. `chomage recovery check` verifies credentials offline.
`chomage --plan` observes live state without applying. `chomage` verifies the published revision and reconciles once with master authority.

## Enforce security through authority

- Use dedicated ServiceAccounts, namespace isolation, Kubernetes RBAC and admission policies. Grant the minimum authority needed so Kubernetes can block privileged actions even if a controller has a bug.
- The editor authenticates with TokenReview and checks each operation with SubjectAccessReview. No hardcoded clients or implicit grants. A recreated Application must never inherit its predecessor's access.
- [Permission](docs/resources/permission.md) controls editor access. [KubernetesAccess](docs/resources/kubernetes-access.md) controls direct client access. Only bootstrap can apply or revoke these grants. The operator lacks RBAC authority to grant them.
- Keep Flux's `git-reader`, the CLI's `git-bootstrap` and the editor's `git-writer` separate. Bootstrap decrypts the master-only writer Key and supplies it only to the editor.
- The password unlocks the master age identity. The master unlocks the operator identity and all managed credentials. Encrypt to the operator only where needed. Decryption and Kubernetes access are separate grants.
- Keep the master password, master identity, bootstrap Git credentials and Talos admin credentials outside the cluster. Never expose plaintext secrets in Git, logs, errors, fixtures or chat.
- Generate or rotate identities only through explicit edits. Preserve independent trust anchors and encrypted recovery material. Recovery must survive loss of workstation state and the dashboard. Provider access and application data backups remain separate dependencies.

## Deliver the platform

`Application/chomage → pinned OCI bundle → CRDs and component releases → operator and editor`

- `chomage init` creates recovery material without a platform pin. Editing the selected private Registry with `chomage create registry` can propose the first missing pin. Preserve existing pins during discovery.
- Keep charts portable. Declare placement in the [bundle](applications/chomage/release/components/). Bootstrap constrains placement and installers through the [platform inventory](integrations/flux/resources/platform.go). Derive grants and rollout checks from it.
- Flux Kustomizations in `chomage-sync` apply cluster-wide CRDs without pruning before syncing components and declarations.
- Operator workloads run in `chomage-system` and the editor in `chomage-editor`. Ordinary Applications and their HelmReleases live in `chomage-apps`. Workloads share `chomage-work-default` or a named `chomage-work-<group>`. Isolated clients run in `chomage-app-<name>` with a UID-specific runtime account.
- Bootstrap seeds the source digest. With explicit self-update delegation, the operator advances it to the Git selection. Otherwise bootstrap does. Choosing a bundle authorizes code execution under its installers.
- Product pushes to `main` trigger incremental builds. Changed platform inputs publish a verified candidate. Several digests can share a version. Stable promotion tags the selected artifact by digest without rebuilding.

## Keep the design maintainable

Favor simplicity and consistency over historical compatibility unless the user requests compatibility.
Remove superseded implementations, aliases, formats and obsolete tests. Avoid speculative migrations.
Keep documentation aligned and explain breaking changes and their operational consequences.
Always preserve user data, interruption safety and recovery guarantees.

## Work autonomously and efficiently

- Use English throughout. Inspect the relevant implementation first. For design requests, discuss before editing.
- Challenge assumptions and explain disagreements. Recommend a simpler solution when the evidence supports it.
- Own the requested outcome. Decide routine details independently. Ask only about consequential ambiguity or missing authority. Continue independent work while waiting.
- Read selectively, batch independent operations and reuse verified information and procedures. Delegate substantial independent work when requested and useful.
- Preserve unrelated work and explicit exclusions. Commit coherent changes regularly. Keep progress updates brief and stop once the outcome is proportionately verified.

## Verify proportionately

**Aim for roughly 10 seconds for the entire local test suite.** This target measures suite runtime. Compilation is separate.
The user handles integration testing. Format changed files and review the complete diff before finishing.

- Skip tests that add little confidence. Never add tests just to raise coverage. Protect important invariants such as refusing to delete on uncertain evidence.
- Use focused Go tests or build an affected component when useful (`make build`, `make operator`, `make editor`). Avoid routine full-suite runs.
- Never weaken safeguards to simplify testing. Report what changed, what was checked and what remains unverified. Distinguish a build, a plan, an applied change and a verified rollout.

## Respect operational boundaries

- Never inspect or modify `background`. Keep `server-setup` read-only. Leave unrelated applications alone.
- Check workflow triggers before pushing. Automatic CI follows an authorized push. Manual CI, stable promotion, instance changes and live operations each need appropriate authorization.
- No VM or disposable cluster creation without an explicit request. Stay off production. Access live infrastructure only when explicitly authorized, including for diagnostics.
- Verify the exact target before destructive actions. Require explicit permission before erasing machines, disks or persistent data, including in a lab.
- Use instance-scoped `chomage kubectl` and `chomage talosctl`. Fix convergence in the product so rerunning it repairs the system. Keep instance procedures with the [CLI](docs/cli/README.md), lab procedures with [tests](tests/README.md) and release instructions with the [workflows](.github/RELEASING.md).

## Where to start

| Question | Start here |
|---|---|
| What can a user declare? | [Resource reference](docs/resources/README.md) · [Loader](configuration/intent/) · [CRDs](applications/chomage/crds/) |
| Who acts on a change? | [Components](docs/components/README.md) · [Ownership](docs/ownership.md) · [Flux delivery](integrations/flux/delivery/README.md) |
| How does an edit reach Git? | [CLI editors](infrastructure/bootstrap/editor/) · [Editor API](applications/chomage/editor/) · [Transactions](configuration/editor/) · [Git](integrations/gitaccess/) |
| How does bootstrap work? | [CLI](infrastructure/bootstrap/main.go) · [Installation](infrastructure/bootstrap/installation/) · [Networking](infrastructure/networking/) · [Grants](integrations/flux/resources/) · [Verification](integrations/flux/delivery/) |
| How do I operate an instance? | [Diagnose convergence](docs/cli/diagnose.md) · [Reset a lab platform](tests/reset-platform.md) · [Recover](docs/cli/recovery-check.md) |
| How do I publish? | [Build and promote](.github/RELEASING.md) · [Build planning](.github/platform.py) |
