# Working on Chomage

A user should be able to describe personal infrastructure in ordinary YAML, commit it and run `chomage`. They should be able to recover on a replacement computer with a trusted private checkout and one master password.

Before writing code, follow one user action through to its observable result. Apply these four principles to the design, including bootstrap and the Applications we ship.

## 1. Declare and reconcile

**Every managed effect follows from a resource and has an authoritative reconciler.** Identify the desired state, who maintains it, what proves convergence and who can remove it.

**Do not implement infrastructure management as an imperative workflow.** Do not hide a command sequence in YAML, an install hook or a controller. Keep imperative operations at the boundary where the owner applies an observed, authorized difference.

`load → validate → observe → compare → plan → apply authorized differences → verify → report status`

- Events prompt a read. Only a difference between valid intent and observed state justifies a write. Cover creation, updates, drift and removal. A converged second pass writes nothing.
- Share planning decisions between plan and apply. Batch independent reads. Order dependent writes by verified prerequisites.
- Distinguish present, absent and unknown. An unreachable machine proves neither a blank disk nor empty etcd. Stop the affected operation when evidence is missing and explain how to obtain it safely.
- Verify identity and ownership before mutation. Use conditional writes. After a timeout, interruption or conflict, read again before retrying. The previous write may have succeeded.
- Remove only owned children proven obsolete by valid intent. A failed read or invalid declaration never authorizes cleanup. Account for external resources that Kubernetes garbage collection cannot remove.
- Verify the observable result before reporting success. Distinguish a request accepted by an API from a ready dependency. If convergence requires a change to user intent or new credentials, report the required edit.

The CLI reconciles the conditions the cluster needs to reconcile resources on its own. Bootstrap runs a privileged reconciliation pass when the cluster cannot yet act or lacks authority. Approval authorizes a specific effect. Recheck its preconditions before acting. Privileged effects follow the ordinary resource model. A Permission has a CRD, reconciliation and status even though only bootstrap can apply the grant.

**Interrupt the design after any write.** Can a fresh reconciler discover what remains, repair later drift and handle withdrawal of intent? If it needs the original execution history, redesign it.

## 2. Simplify and derive

**Ask only for decisions the user needs to make.** Use Chomage's knowledge of infrastructure, approved policy and fresh observations to supply context that underlying tools require. Prefer a reference when the user's intent is a relationship. Recompute the result when either side changes.

For example, if a DNS name should follow an Application's published endpoint, let the user identify the Application. Derive the target from its current endpoint. If several endpoints qualify, ask for the meaningful choice. If observation fails, report the uncertainty and preserve the existing record.

A Chomage resource can earn its place by removing duplicated facts, expressing a relationship, enforcing policy or coordinating a lifecycle, even when another operator performs every underlying action. Avoid wrappers that only rename fields or make APIs look alike.

| Fact | Representation |
|---|---|
| A choice the user must make | A field on its owning resource in Git |
| An independently managed entity | A named resource such as `Machine`, `Registry` or `Application` |
| An independent relationship | A resource such as `ClusterMember`, `NetworkMember` or `Permission` |
| A requirement another controller must maintain on behalf of a parent | A derived child resource in the target system |
| A value computable from inputs | Compute it where needed |
| A fact available from infrastructure | A fresh observation |
| A reconciliation result | Status in the system that owns it |
| A managed credential | One encrypted [Key](docs/resources/core/key.md) |
| An implementation detail | Internal code |

**Git owns durable user intent. Controllers own derived intent.** Keep derived children out of instance Git. Reconstruct them from their parents, dependencies and observations. Preserve irreplaceable inputs such as credentials and application data independently. Never store progress flags, discovery results or execution journals in instance YAML.

## 3. Reuse and delegate

**Choose the user-facing declaration and the implementation independently.** Use an existing resource directly when it already expresses the intent. Otherwise derive the resources existing operators need. Implement only the behavior that remains missing.

Consider how an ordinary [Application](docs/resources/core/application.md) reaches a running workload.

1. The user declares an Application in Git. Flux syncs it into Kubernetes.
2. The [Application controller](applications/core/operator/application.go) derives a HelmRelease and the Flux resources for the chart’s definitions. The [access controller](applications/core/access/) reconciles the workload namespace, identities and grants.
3. Flux reconciles the definitions through Kustomize and the release through Helm. Kubernetes controllers maintain the resulting workloads.

The Application controller never runs Helm itself. A missing HelmRelease can be rebuilt from the Application and its dependencies. A missing Pod is repaired by the workload controller. Each owner can act without replaying the original installation.

- Compose through public resources and observed status. Never call another controller's internals, borrow its credentials or bypass it with a provider call. For example, request storage through a PersistentVolumeClaim when that expresses the need.
- Give each managed field one authoritative writer. Separate ownership of a child's desired specification from ownership of its effects and status. Use stable identities and Kubernetes owner references where their scope and lifecycle fit. Verify parent identity across deletion and recreation.
- Observe dependencies through their resources and current status. Report what is pending or blocked. Ensure changes to dependencies and external drift can trigger a fresh comparison. Avoid circular readiness dependencies.
- When another Application is unavailable, report the missing capability on the affected resource and keep reconciling independent work. For example, the updater can discover releases without the editor. Only automatic publication needs it.
- Define shared ownership explicitly. When several inputs contribute to one external object, one reconciler must combine them, detect conflicts and remove only withdrawn contributions. Never let the last writer silently win.
- Reuse an existing controller when its responsibility and authority fit. Split processes for distinct trust, lifecycle or execution needs. A new domain need not imply a new binary, API group or plugin framework.

## 4. Build from Applications

**Applications are the unit of delivery and extension.** An Application can provide workloads, APIs, controllers or a combination of them. Prefer delivering new functionality as an Application. Keep domain knowledge with the Application that owns it.

- **Core** contains only what Chomage needs to bootstrap, establish trust, recover and deliver Applications. Justify each responsibility separately. Needing connectivity during bootstrap does not put every networking feature in core.
- **The official distribution** assembles compatible components into a release. Shipping an editor, updater or DNS service by default is a distribution choice. It gives that Application no claim to a place in core or to additional privileges.
- **Third-party Applications** must be able to extend Chomage from independently managed registries without changes to Chomage itself. Design the same public mechanisms for official, community and private Applications. Keep each Application's API groups, schemas, validation, controllers, documentation and tests with its implementation.

**Design for independently published Applications.** For example, the author of a community mail operator should be able to introduce `MailDomain` under their own API group and derive authorized DNS resources through a public API. The DNS service should need no knowledge of mail. The user should be able to select the package and approve its required access without anyone adding mail-specific code to bootstrap, the loader, editor, dashboard or release.

Keep the mail example hypothetical and outside this repository. Use the [HTTP example](applications/http/) for any temporary test CRDs.

Start the [resource catalog](configuration/catalog/) with the CRDs [selected by the distribution](distribution/applications.txt). Delegate [definitions supplied by Applications](docs/resources/core/application.md#resources-supplied-by-an-application) to Flux through an OCIRepository and Kustomization for each Application. Use the same digest as the release and retain CRDs on withdrawal. Keep derived definitions out of instance Git. A single commit can declare an Application and resources that depend on its API, even on an empty cluster.

Derive grant targets and online editor schemas from verified, established definitions. Keep typed checks for relationships and behavior Chomage owns. Offline validation checks each declaration’s structure and reports any schema checks it defers. Local schemas are optional and confer no authority. Never accept arbitrary manifests just because an Application supplies them.

**Delegate authority at the Registry boundary.** The CLI reconciles Registry trust and the limits on what the cluster can grant. Approval covers charts under the repository prefix, including the namespaced APIs they provide. Derive only the access Flux needs to sync those resources and the isolated provider needs to observe them and report status. Keep editor access and direct client grants separate.

### Designing a new Application

Use the [Application design template](.github/application-design/TEMPLATE.md) to define the Application’s purpose, scope, CRDs, status and reconciliation. Describe only the dependencies it needs to understand. Keep each proposal and its implementation status in `applications/<name>/DESIGN.md`. Follow the [implementation guide](.github/application-design/IMPLEMENT.md). Keep contributor guidance in the Application’s README and explain the public API, its use and the effects of removal in its `docs/` directory. Only changes to shared responsibilities require a central ownership edit.

## Work with the current platform

### Instance resources

Keep the `chomage` repository reusable and free of instance-specific knowledge. Keep instance declarations and encrypted recovery material in a private checkout such as `chomage-lab`. Flux reads `main` directly without a generated branch, Kustomize files or special directory layout.

Each document has `apiVersion`, `kind`, `metadata.name` and `spec`. Identity is **API group, kind and name**. The version describes the representation. Use the owning Application’s group for declarations, references, watches and grants. Core uses `chomage.dev/v1`. The editor checks Git access separately under `git.chomage.dev` using group-qualified resource names.
Discover `*.yaml` recursively, including documents separated by `---`. Paths, order and wizard history carry no meaning.

Keep `configuration/` independent of Applications, the distribution and bootstrap. It reads CRD schemas, preserves YAML streams and stages resource transactions. The distribution selects the schemas. The [instance package](infrastructure/bootstrap/instance/) assembles the typed inventory and calls each Application’s checks for the CLI and editor.

For a new or changed resource, trace one handwritten example through parsing, validation, CRD schema, editing, admission, permissions, reconciliation and removal. Keep types, defaults and references consistent. Document the contract with a small example.

### Assign authority

Consult the [ownership matrix](.github/OWNERSHIP.md) before changing a writer. Update it when responsibility moves and distinguish implemented behavior from proposals. Keep ordinary changes within existing grants. An Application using a trusted Registry needs only a Git change. Granting it editor access requires bootstrap.

| Owner | Responsibility |
|---|---|
| Bootstrap CLI | Verify committed `main`, machines and trust. Install and recover without a working cluster. Reconcile Talos networking, platform identities, Registry approvals, privileged grants and admission. |
| CLI editors and editor service | Publish explicit, validated Git transactions. The service authenticates and authorizes callers. |
| Flux | Fetch Git and OCI artifacts, sync schemas and declarations, and reconcile HelmReleases with scoped identities. |
| Application controller | Maintain each ordinary Application’s HelmRelease, definition source and Kustomization. Report Application status. |
| Access controller | Reconcile workload namespaces, identities, installers and grants for Flux and isolated providers. Retain namespaces after uninstall. |
| Updater | Observe approved Registries, report Registry and UpdatePolicy status and request authorized pin edits through the editor. |
| Permission controller | Compare declared grants with live Roles and bindings and report differences. |
| Network controller | Share the [network plan](applications/networking/plan/plan.go) with the CLI and report status. Only the CLI verifies and changes Talos interfaces. |
| Kubernetes and Talos | Kubernetes schedules and maintains workloads. Talos manages the host OS and Kubernetes node services. |

### Protect delegated effects and recovery

- Treat permission to declare a resource as authority to cause its effects. Constrain the targets and fields a caller can influence. Keep provider credentials with the reconciler that needs them.
- Use dedicated ServiceAccounts, namespace isolation, Kubernetes RBAC and admission policies. Enforce least privilege independently of controller correctness. A recreated Application must never inherit its predecessor's access.
- [Permission](docs/resources/editor/permission.md) controls editor access. [KubernetesAccess](docs/resources/core/kubernetes-access.md) controls direct client access. Only bootstrap can apply or revoke these grants. Keep grant authority out of the operator.
- The editor authenticates with TokenReview and checks each operation with SubjectAccessReview. Adding a client requires no editor code. Never hardcode clients or grant implicit access.
- Separate Flux's `git-reader`, the CLI's `git-bootstrap` and the editor's `git-writer`. Only a distribution with the editor creates or unlocks its master-only writer Key. Bootstrap supplies it only to the editor.
- The password unlocks the master age identity. The master unlocks the operator identity and all managed credentials. Encrypt to the operator only where needed. Grant decryption and Kubernetes access independently.
- Keep the master password, master identity, bootstrap Git credentials and Talos admin credentials outside the cluster. Never expose plaintext secrets in Git, logs, errors, fixtures or chat.
- Create or rotate identities only during explicit initialization or edits. Reconciliation never generates replacements. Preserve independent trust anchors and encrypted recovery material. Recovery must survive loss of workstation state and the dashboard. Provider access and application data backups remain separate dependencies.

### Separate editing from reconciliation

Reconciliation never edits Git directly. A policy authorizing a change to durable intent goes through the same editor and permission checks as any other client.

- Share transaction and publication logic between CLI editors and the service. Callers address resources. The editor locates documents and chooses placement for new ones.
- Validate the entire proposed collection. Create a managed NetworkMember and its Key together. Reject deletion of a referenced Key unless the same transaction resolves its references.
- Preserve comments, unrelated documents, local edits and unchanged ciphertext. Publish one commit against the reviewed revision.
- CLI editors show the exact combined diff before approval. Preserve the user's work on rejection. No diff means no prompt or commit.

`chomage --validate` checks local configuration offline. Add `--schemas <path>` to check third-party declarations against local CRDs. `chomage recovery check` verifies credentials offline.
`chomage --plan` observes live state without applying. `chomage` verifies the published revision and reconciles once with master authority.

### Deliver the platform

`Application/chomage → pinned OCI bundle → CRDs and component releases → Application, access, Network and Permission controllers, editor and updater`

- `chomage init` creates recovery material without a platform pin. Editing the selected private Registry with `chomage create registry` can propose the first missing pin. Preserve existing pins during discovery.
- Select Applications in [applications.txt](distribution/applications.txt) and keep their component ownership in [components.json](distribution/components.json). Build the CLI and bundle from the same selection.
- Keep each Application's HelmRelease templates in `applications/<name>/releases/` and declare placement there. Keep charts portable. The [shared controller packaging](packaging/controller/) provides a Dockerfile and Helm chart. Bootstrap constrains placement and installers through the [platform inventory](integrations/flux/resources/platform.go). Derive grants and rollout checks from it.
- Flux Kustomizations in `chomage-sync` apply the distribution’s CRDs without pruning before syncing components and declarations. The `chomage` and `chomage-extensions` Kustomizations [select declarations by API group](integrations/flux/resources/split.go) from the same Git revision. A missing third-party API must never block its provider.
- In the official distribution, the Application, access, Network and Permission controllers run separately in `chomage-system`, the editor in `chomage-editor` and the updater in `chomage-updater`. Ordinary Applications and their HelmReleases live in `chomage-apps`. Workloads share `chomage-work-default` or a named `chomage-work-<group>`. Isolated clients run in `chomage-app-<name>` with a UID-specific runtime account.
- Bootstrap seeds the source digest. With explicit self-update delegation, the operator advances it to the Git selection. Otherwise bootstrap does. Choosing a bundle authorizes code execution under its installers.
- Product pushes to `main` trigger incremental builds. Changed platform inputs publish a verified candidate. Several digests can share a version. Stable promotion tags the selected artifact by digest without rebuilding.

## Write user documentation from the user's perspective

**Every time you write or revise user-facing documentation, delegate the prose to a fresh subagent with no conversation history (`fork_turns="none"`).** This applies to user guides, concepts, resource references and user-facing README sections, including documentation written during a code change. The assigned writer drafts the text directly without further delegation. Engineering designs and contributor instructions are separate.

1. **Prepare a brief.** Give the writer the reader's goal, the one idea they should remember, the intended public behavior, the choices the user makes and one concrete example. Use the user's instructions and the approved public design. Supply only the relevant schema facts and any user-facing prose needed for context. Never forward implementation notes, code excerpts, diffs, development history or internal design discussions.
2. **Keep the writer isolated.** Explicitly deny permission to read even one line of implementation code. Instruct the writer to use only the brief, call no tools, inspect no files and return Markdown to the parent. Never reuse an agent that has seen the implementation. If context is missing, the writer asks the parent. If code enters the writer's context, discard the draft and start fresh.
3. **Explain the API as intended.** Start with what the user can accomplish and why it matters. Show how the resources fit together, what to declare and what a change means. Leave out internal machinery, implementation progress and comparisons with the code. A partial implementation must never redefine a resource. For example, a DNSRecord declares one value for a DNS name and type. An IP address is one possible value.
4. **Review the contract.** The parent checks field names, types, required fields, defaults, allowed values and YAML examples against the public schema. Neither parent nor writer may consult implementation code or tests to infer, verify or qualify behavior for user documentation. Never claim that the prose matches the code. If the schema and intended behavior disagree, flag the discrepancy separately for the maintainer and use a schema-valid example. Send prose revisions back to the isolated writer. The parent applies the text and checks links and formatting.

## Keep changes simple and verifiable

- Use English throughout. For engineering work, inspect the implementation first. For user documentation, follow the writing rule above. Discuss design requests before editing. Challenge assumptions and explain disagreements.
- Prefer one coherent behavior, native Kubernetes, Flux, Helm, Talos and WireGuard mechanisms and established Go libraries. Share decisions across callers. Minimize configuration, dependencies and moving parts. Avoid special cases for particular applications, providers or installations.
- Generalize from concrete needs. Question earlier decisions and refactor when it substantially simplifies the result. Prefer a clean breaking change over a compatibility layer unless the user requests backward compatibility. Remove superseded implementations, aliases, formats and obsolete tests. Avoid speculative migrations.
- Keep documentation current. Explain breaking changes and their operational consequences. Always preserve user data, interruption safety and recovery guarantees.
- Decide routine details independently. Ask only about consequential ambiguity or missing authority. Continue independent work while waiting. Read selectively, batch independent operations and reuse verified information. Delegate substantial independent work when requested and useful.
- Preserve unrelated work and explicit exclusions. Commit coherent changes regularly. Keep progress updates brief. Format changed files and review the complete diff before finishing.
- Test the invariants most at risk, such as convergence after interruption or refusal to delete on uncertain evidence. Skip low-value coverage tests. Never weaken safeguards for testing.
- Use focused Go tests or build an affected component when useful (`make build`, `make operator`, `make access`, `make network`, `make permission`, `make editor`). Avoid routine full-suite runs. Aim for roughly 10 seconds for the entire local suite, excluding compilation. The user handles integration testing.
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
| What can a user declare? | [Resource reference](docs/resources/README.md) · [YAML resources](configuration/resources/) · [Instance](infrastructure/bootstrap/instance/) · [Distribution](distribution/README.md) |
| Who acts on a change? | [Components](docs/integrations/README.md) · [Ownership](.github/OWNERSHIP.md) · [Flux delivery](integrations/flux/delivery/README.md) |
| How does an edit reach Git? | [CLI editors](infrastructure/bootstrap/editor/) · [Editor API](applications/editor/) · [Transactions](configuration/transactions/) · [Git](integrations/gitaccess/) |
| How does bootstrap work? | [CLI](infrastructure/bootstrap/main.go) · [Installation](infrastructure/bootstrap/installation/) · [Networking](infrastructure/networking/) · [Grants](integrations/flux/resources/) · [Verification](integrations/flux/delivery/) |
| How do I operate an instance? | [Diagnose convergence](docs/cli/diagnose.md) · [Reset a lab platform](tests/reset-platform.md) · [Recover](docs/cli/recovery-check.md) |
| How do I publish? | [Build and promote](.github/RELEASING.md) · [Build planning](.github/platform.py) |
