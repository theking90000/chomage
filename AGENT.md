# Working on Chomage

## First principle — declare the outcome and reconcile it

**Every managed effect must follow from a resource and have an authoritative reconciler.**
A user describes the infrastructure they want in ordinary YAML, commits it and runs `chomage`.
They should be able to recover on a replacement computer with a trusted private checkout and one master password.
Ask for meaningful intent. Keep the work of achieving and maintaining it inside the product.

**Do not implement infrastructure management as an imperative workflow.** This applies to the CLI, controllers, charts, integrations and applications we build.

- Express dependencies as resources. When another operator owns an effect, declare what it should maintain and observe its result. Never bypass it with a direct provider call, install hook, script or second writer.
- Keep imperative operations at the boundary where the owning reconciler applies a verified, authorized difference. A provider client may issue a create request. Its caller must be able to determine from fresh observations whether creation is still needed.
- Never rely on a command having run, an event having arrived once, or a remembered sequence of completed steps. Wrapping a command in YAML or moving a script into an operator still leaves an imperative workflow.
- Apply the same rules to bootstrap. The CLI runs a privileged reconciliation pass when continuous in-cluster reconciliation lacks the authority or cannot run. Approval authorizes a specific effect. Recheck its preconditions before acting.

**Review every design by interrupting it mentally after any write.** If the process disappears, can a fresh reconciler discover what remains, repair later drift and safely handle withdrawal of intent? If it needs the original execution history, redesign it.

## Compose operators through resources

Follow one user action through to its observable result before writing code. At each boundary identify the desired resource, who maintains it, what evidence shows convergence and who can remove it.

For an ordinary [Application](docs/resources/application.md), the existing chain is:

1. The user declares an Application in Git. Flux syncs it into Kubernetes.
2. The [Application controller](applications/chomage/operator/application.go) derives and maintains an owned HelmRelease. It observes the release to report Application status.
3. Flux reconciles the release through Helm. Kubernetes controllers maintain the resulting workloads.

The Application controller never runs Helm itself. A missing HelmRelease can be rebuilt from the Application and its dependencies. A missing Pod is repaired by the workload controller. Each owner can act without replaying the original installation.

Use this pattern across services. For example, in a **proposed** DNS integration, a mail controller would derive records for its domain. A certificate controller could declare a temporary TXT value for a challenge. Only the DNS operator would need provider credentials. It would reconcile all authorized contributions to a record set and preserve other values when one challenge ends. Neither consumer would need to know the provider or the other consumer.

- Prefer an existing resource and operator when they already express the requirement. An application can request storage with a PersistentVolumeClaim. A Chomage controller can itself compose several existing operators.
- Give each managed field one authoritative writer. Separate ownership of a child's desired specification from ownership of its effects and status. Use stable identities and Kubernetes owner references where their scope and lifecycle fit. Verify parent identity across deletion and recreation.
- Observe dependencies through their resources and current status. Report what is pending or blocked. Ensure changes to dependencies and external drift can trigger a fresh comparison. Avoid circular readiness dependencies.
- Define shared ownership explicitly. When several inputs contribute to one external object, one reconciler must combine them, detect conflicts and remove only withdrawn contributions. Never let the last writer silently win.
- Reuse an existing controller when its responsibility and authority fit. Split processes for distinct trust, lifecycle or execution needs. A new domain need not imply a new binary, API group or plugin framework.

## Decide where each fact belongs

Keep reusable code, controllers, charts and integrations in `chomage`. Keep instance declarations and encrypted recovery material in a private checkout such as `chomage-lab`. Flux reads `main` directly without a generated branch, Kustomize files or special directory layout.

| Fact | Representation |
|---|---|
| A choice the user must make | A field on its owning resource in Git |
| An independently managed entity | A named resource such as `Machine`, `Registry` or `Application` |
| An independent relationship | A resource such as `ClusterMember`, `NetworkMember` or `Permission` |
| A requirement another controller must maintain on behalf of a parent | A derived child resource in the target system |
| A value computable from inputs | Compute it where needed |
| A fact available from infrastructure | A fresh observation |
| A reconciliation result | Status in the system that owns it |
| A managed credential | One encrypted [Key](docs/resources/key.md) |
| An implementation detail | Internal code |

**Git owns durable user intent. Controllers own derived intent.** Keep derived children out of instance Git. Reconstruct them from their parents, dependencies and observations. Preserve irreplaceable inputs such as credentials and application data independently. Never store progress flags, discovery results or execution journals in instance YAML.

The current instance format uses `apiVersion: chomage.dev/v1`, `kind`, `metadata.name` and `spec`. Identity is **kind plus name**.
Discover `*.yaml` recursively, including documents separated by `---`. Paths, order and wizard history carry no meaning.

For a new or changed resource, trace one handwritten example through parsing, validation, CRD schema, editing, admission, permissions, reconciliation and removal. Keep types, defaults and references consistent. Document the contract with a small example. Privileged effects follow the same model. A Permission has a CRD, reconciliation and status even though only bootstrap can apply the grant.

## Reconcile from evidence

`load → validate → observe → compare → plan → apply authorized differences → verify → report status`

- Events prompt a read. Only a difference between valid intent and observed state justifies a write. Cover creation, updates, drift and removal. A converged second pass writes nothing.
- Share planning decisions between plan and apply. Batch independent reads. Order dependent writes by verified prerequisites.
- Distinguish present, absent and unknown. An unreachable machine proves neither a blank disk nor empty etcd. Stop the affected operation when evidence is missing and explain how to obtain it safely.
- Verify identity and ownership before mutation. Use conditional writes. After a timeout, interruption or conflict, read again before retrying. The previous write may have succeeded.
- Remove only owned children proven obsolete by valid intent. A failed read or invalid declaration never authorizes cleanup. Account for external resources that Kubernetes garbage collection cannot remove.
- Verify the observable result before reporting success. Distinguish a request accepted by an API from a ready dependency. If convergence requires a change to user intent or new credentials, report the required edit.

## Assign authority

Consult the [ownership matrix](docs/ownership.md) before changing a writer. Update it when responsibility moves and distinguish implemented behavior from proposals. Keep ordinary changes within existing grants. An Application using a trusted Registry and established workload group needs only a Git change. Granting it editor access requires bootstrap.

| Owner | Responsibility |
|---|---|
| Bootstrap CLI | Verify committed `main`, machines and trust. Install and recover without a working cluster. Reconcile Talos networking, platform identities, workload namespaces, installers, privileged grants and admission. Retain namespaces after uninstall. |
| CLI editors and editor service | Publish explicit, validated Git transactions. The service authenticates and authorizes callers. |
| Flux | Fetch Git and OCI artifacts, sync schemas and declarations, and reconcile HelmReleases with scoped identities. |
| Application controller | Maintain ordinary Applications' HelmReleases and report Application status. |
| Updater | Observe approved Registries, report Registry and UpdatePolicy status and request authorized pin edits through the editor. |
| Permission controller | Compare declared grants with live Roles and bindings and report differences. |
| Network controller | Share the [network plan](configuration/intent/network_plan.go) with the CLI and report status. Only the CLI verifies and changes Talos interfaces. |
| Kubernetes and Talos | Kubernetes schedules and maintains workloads. Talos manages the host OS and Kubernetes node services. |

## Protect delegated effects and recovery

- Treat permission to declare a resource as authority to cause its effects. Constrain the targets and fields a caller can influence. Keep provider credentials with the reconciler that needs them.
- Use dedicated ServiceAccounts, namespace isolation, Kubernetes RBAC and admission policies. Enforce least privilege independently of controller correctness. A recreated Application must never inherit its predecessor's access.
- [Permission](docs/resources/permission.md) controls editor access. [KubernetesAccess](docs/resources/kubernetes-access.md) controls direct client access. Only bootstrap can apply or revoke these grants. Keep grant authority out of the operator.
- The editor authenticates with TokenReview and checks each operation with SubjectAccessReview. Adding a client requires no editor code. Never hardcode clients or grant implicit access.
- Separate Flux's `git-reader`, the CLI's `git-bootstrap` and the editor's `git-writer`. Bootstrap decrypts the master-only writer Key and supplies it only to the editor.
- The password unlocks the master age identity. The master unlocks the operator identity and all managed credentials. Encrypt to the operator only where needed. Grant decryption and Kubernetes access independently.
- Keep the master password, master identity, bootstrap Git credentials and Talos admin credentials outside the cluster. Never expose plaintext secrets in Git, logs, errors, fixtures or chat.
- Create or rotate identities only during explicit initialization or edits. Reconciliation never generates replacements. Preserve independent trust anchors and encrypted recovery material. Recovery must survive loss of workstation state and the dashboard. Provider access and application data backups remain separate dependencies.

## Separate editing from reconciliation

Reconciliation never edits Git directly. A policy authorizing a change to durable intent goes through the same editor and permission checks as any other client.

- Share transaction and publication logic between CLI editors and the service. Callers address resources. The editor locates documents and chooses placement for new ones.
- Validate the entire proposed collection. Create a managed NetworkMember and its Key together. Reject deletion of a referenced Key unless the same transaction resolves its references.
- Preserve comments, unrelated documents, local edits and unchanged ciphertext. Publish one commit against the reviewed revision.
- CLI editors show the exact combined diff before approval. Preserve the user's work on rejection. No diff means no prompt or commit.

`chomage --validate` checks local configuration offline. `chomage recovery check` verifies credentials offline.
`chomage --plan` observes live state without applying. `chomage` verifies the published revision and reconciles once with master authority.

## Deliver the platform

`Application/chomage → pinned OCI bundle → CRDs and component releases → operator and editor`

- `chomage init` creates recovery material without a platform pin. Editing the selected private Registry with `chomage create registry` can propose the first missing pin. Preserve existing pins during discovery.
- Keep charts portable. Declare placement in the [bundle](applications/chomage/release/components/). Bootstrap constrains placement and installers through the [platform inventory](integrations/flux/resources/platform.go). Derive grants and rollout checks from it.
- Flux Kustomizations in `chomage-sync` apply cluster-wide CRDs without pruning before syncing components and declarations.
- Operator workloads run in `chomage-system` and the editor in `chomage-editor`. Ordinary Applications and their HelmReleases live in `chomage-apps`. Workloads share `chomage-work-default` or a named `chomage-work-<group>`. Isolated clients run in `chomage-app-<name>` with a UID-specific runtime account.
- Bootstrap seeds the source digest. With explicit self-update delegation, the operator advances it to the Git selection. Otherwise bootstrap does. Choosing a bundle authorizes code execution under its installers.
- Product pushes to `main` trigger incremental builds. Changed platform inputs publish a verified candidate. Several digests can share a version. Stable promotion tags the selected artifact by digest without rebuilding.

## Keep changes simple and verifiable

- Use English throughout. Inspect the implementation first. Discuss design requests before editing. Challenge assumptions and explain disagreements.
- Prefer one coherent behavior, native Kubernetes, Flux, Helm, Talos and WireGuard mechanisms and established Go libraries. Share decisions across callers. Minimize configuration, dependencies and moving parts. Avoid special cases for particular applications, providers or installations.
- Generalize from concrete needs. Question earlier decisions and refactor when it substantially simplifies the result. Favor simplicity over historical compatibility unless requested. Remove superseded implementations, aliases, formats and obsolete tests. Avoid speculative migrations.
- Keep documentation current. Explain breaking changes and their operational consequences. Always preserve user data, interruption safety and recovery guarantees.
- Decide routine details independently. Ask only about consequential ambiguity or missing authority. Continue independent work while waiting. Read selectively, batch independent operations and reuse verified information. Delegate substantial independent work when requested and useful.
- Preserve unrelated work and explicit exclusions. Commit coherent changes regularly. Keep progress updates brief. Format changed files and review the complete diff before finishing.
- Test the invariants most at risk, such as convergence after interruption or refusal to delete on uncertain evidence. Skip low-value coverage tests. Never weaken safeguards for testing.
- Use focused Go tests or build an affected component when useful (`make build`, `make operator`, `make editor`). Avoid routine full-suite runs. Aim for roughly 10 seconds for the entire local suite, excluding compilation. The user handles integration testing.
- Stop once proportionately verified. Report changes, checks and remaining uncertainty. Distinguish a build, a plan, an applied change and a verified rollout.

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
