# Working on Chomage

Chomage is a personal infrastructure manager. A person should be able to describe infrastructure in ordinary YAML, commit it, and run `chomage`. They should be able to do the same from a replacement computer with a trusted private checkout and one master password.

Work in English, including code, errors, documentation and commits. Start with the requested user journey. If the user asks for an explanation or a design discussion, answer before changing anything.

## The model

**Git holds intent. Infrastructure supplies observations.** Every reconciler follows the same rule.

```text
load and validate → observe → compare → apply authorized differences → verify
```

- Observe through SSH, Talos and Kubernetes. Keep runtime status in the systems that own it. Derive what you can from resources, credentials and live APIs. Never write installation stages, pending flags, discovery results or execution journals into instance YAML.
- A second run against a converged system must have no work to do. After interruption, observe again. A timeout after a write means the outcome is unknown. Check the target before retrying.
- Distinguish absent, present and unknown. An unreachable machine is never evidence of a blank disk or empty etcd. Stop the affected operation when identity, ownership or state is ambiguous. Explain which observation is missing and how to obtain it safely.
- **Reconciliation never writes Git.** Missing credentials or inconsistent references are validation errors. Repair them through an explicit edit. Do not silently generate replacements during apply.

## Two repositories, one resource model

This repository contains the reusable product. Keep code, charts, container builds, CRDs, RBAC, admission policies and deployment templates here. A private instance such as `chomage-lab` contains the user's YAML resources and encrypted recovery material on `main`. Flux consumes that same branch directly. Require no generated branch, rewrite step, Kustomize files or directory convention.

| If the question is about… | Start here |
|---|---|
| What the user can declare | [Resource reference](docs/resources/README.md) and [shared loader](configuration/intent/) |
| What a command does | [CLI entry point](infrastructure/bootstrap/main.go), [explicit editors](infrastructure/bootstrap/editor/) and [Git access](integrations/gitaccess/) |
| How a host joins or recovers | [Installation](infrastructure/bootstrap/installation/), [machine APIs](infrastructure/machines/) and [networking](infrastructure/networking/) |
| What bootstrap puts in Kubernetes | [Resource definitions](integrations/flux/resources/) and [comparison, apply and verification](integrations/flux/delivery/) |
| What runs continuously | [Application and Network controllers](applications/chomage/operator/) and [Flux ownership](docs/gitops.md#ownership) |

An instance document has `apiVersion: chomage.dev/v1`, `kind`, `metadata.name` and `spec`. Its identity is **kind plus name**. Discover `*.yaml` recursively and support multiple documents separated by `---`. File paths, ordering and wizard history carry no meaning. Handwritten resources must work.

Model independent facts separately. A `Machine` describes a host and its initial SSH address. A `ClusterMember` assigns a role. A `NetworkMember` joins a `Network` and declares a private address, optional WireGuard endpoint, relay permission and key reference. This lets a peer exist without joining Kubernetes. Keep [current installer limits](docs/resources/network.md) separate from the resource model.

Before adding configuration, ask who owns it and when it changes. Derive it if possible. Use a field for a property of one resource. Use a named resource when something has its own lifecycle, can be shared or describes an independent relationship. For example, a Registry can serve many applications. A toggle for one cluster's operator belongs on that Cluster.

**Every successful editor transaction takes a consistent commit to another consistent commit.** Validate the complete proposed collection before publishing. Create a managed NetworkMember and its Key together. Reject deletion of a referenced Key unless the same transaction resolves the references. Preserve comments, unrelated documents, user edits and unchanged ciphertext. Group related documents near their owner when convenient.

## Commands and authority

| Entry point | Contract |
|---|---|
| `chomage init` | Initialize a recoverable instance for an existing private Git remote. Keep provider-specific helpers optional. |
| `chomage create …` and other explicit editors | Show one exact Git diff for the whole change. On approval commit and push. Preserve the user's work on rejection. No diff means no prompt or commit. |
| `chomage --validate` | Check local configuration without credentials or network access. |
| `chomage --plan` | Observe and report differences without applying them. |
| `chomage` | Verify the committed revision and reconcile once with master authority. Avoid repeated confirmations for declared intent. Require explicit permission before erasing a verified machine and disk. |

Bootstrap must work with a missing or broken cluster. It handles initial provisioning, private management connectivity, trust, platform installation, privileged permissions and recovery. Let existing controllers do continuous work.

```text
Git → Flux → Chomage Application → Chomage controller → HelmRelease
    → Flux helm-controller → Deployment → ReplicaSet → Pods
```

Events tell controllers when to look. Differences determine what to change. Find the first layer that has fallen behind. Check the fetched Git revision, applied revision, live resource, HelmRelease generation and rollout in order. A healthy Flux controller can coexist with a failed release.

**Share the decision logic wherever responsibilities overlap.** The CLI and Network controller use the [same network plan](configuration/intent/network_plan.go). The controller watches referenced declarations and updates Network status. Only the CLI verifies and changes the Talos interface. Keep Talos admin credentials out of the cluster.

**One authoritative writer per field.** Reconcile the complete set of owned resources, including safe removal when a valid declaration no longer needs a child. Invalid input or an uncertain observation never authorizes removal.

`init` creates the Cluster, selected Registry and recovery Keys without a platform pin. Only an explicit `chomage create registry` edit of the selected private Registry discovers a missing initial `Application/chomage`. Review it with any new credential in one diff. Preserve every existing pin. Installation requires the Git pin. Its digest selects the [Flux bundle](applications/chomage/release/). Bootstrap owns the source URL, schema and platform Kustomizations, service accounts, RBAC and admission checks. It seeds the digest. The CLI and operator share [digest comparison](integrations/flux/source/digest.go) and [delegation and status checks](integrations/flux/source/status.go). Only the operator advances an existing pin while self-update is delegated. Otherwise bootstrap does. Flux alone owns both child chart sources and HelmReleases. Treat the ability to select a bundle as authority to run code under the scoped installers.

Keep the dashboard an optional in-cluster application. It can show observations and edit the same Git resources. Recovery must work without it. Add a dedicated controller or sidecar only for a concrete responsibility that existing controllers cannot handle, such as application-specific account provisioning.

## Recovery and secrets

- [Recovery](docs/recovery.md) must survive loss of the workstation, its SSH agent, home directory, client certificates and local profiles. Use `chomage recovery check` to verify credentials from a checkout. Git provider access, external services and backups of application data remain separate dependencies.
- Store one [Key](docs/resources/key.md) per credential. Encode binary age ciphertext as base64. Derive managed public keys where possible. Retain independent trust anchors such as the Git server host pin. Generate or rotate identities only through explicit edits.
- The password unlocks the master age identity. The master unlocks the operator identity and all managed credentials. Encrypt selected credentials to both recipients so either can decrypt them. Never give the cluster the master password, master identity or bootstrap Git writer.
- Keep Flux's `git-reader`, the CLI's `git-bootstrap` and the cluster editor's `git-writer` separate. Permission to decrypt a secret and Kubernetes permission to use it are separate decisions. Never expose plaintext secrets in Git, logs, errors, fixtures or chat.

## How to change the product

1. **Find the owner.** Follow one concrete change from input to observation and mutation. Check the [architecture](docs/architecture.md) and [ownership matrix](docs/ownership.md) against current code. Update the matrix when a responsibility moves. Distinguish implemented behavior from design goals.
2. **Simplify first.** Can a field be derived, a branch deleted or the work delegated to Talos, Kubernetes, Flux, Helm or WireGuard? Prefer native Go clients and established libraries. Generalize the rule that explains today's cases. Avoid frameworks, speculative flags, duplicated inventories and special cases for a previous lab version, digest, provider or workstation.
3. **Keep the contract aligned.** For a resource change, check [parsing and validation](configuration/intent/), including YAML scalar types, [CRD schema](applications/chomage/crds/), [installer permissions](integrations/flux/resources/resources.go), editors, consumers and the resource reference. Document meaning, defaults, dependencies and ownership with a small inline example. Avoid a second copy of the example or a development journal.
4. **Preserve boundaries.** Keep observation separate from writes. Verify ownership and use conditional updates. Order dependent operations, batch independent reads where appropriate and avoid repeated remote checks per object. Preserve identity checks, private management APIs and destructive-operation safeguards.
5. **Verify proportionately.** Build the affected binary with `make build` or `make operator`. Run focused Go tests for the changed packages. For a reconciliation change, check drift, a no-op second pass and the relevant refusal case. Prefer a real authorized lab check over building a simulated environment. Avoid unrelated demos, new VMs and repeated full-suite runs.
6. **Finish the requested change.** Review the diff. State what changed, what was actually tested, what remains unverified and the shortest way to try it. A build, a live plan, an applied change and a verified rollout are different results. Stop when the requested outcome is complete.

## Operating boundaries for agents

Product permissions and your authorization to act are separate. Check the user's current scope before touching a live system. Keep production off limits and the legacy `server-setup` reference read-only. Never assume a disposable lab authorizes erasure.

For authorized diagnostics, run `chomage --plan -v` from the instance checkout for timings or use `-vv` for resource details and HTTP counts. Inspect the relevant APIs through `chomage kubectl` and `chomage talosctl`. Fix convergence in the product so rerunning it repairs the system. Avoid manual cluster changes that hide a bug. Verify the exact target before any destructive action.

Respect existing approvals and their limits. A Git push, remote CI run, OCI publication, credential change and live deployment have different effects. Check workflow triggers before pushing. If authorization is missing, ask for the smallest useful scope and continue independent local work. Never embed personal access details or session-specific approvals in this guide.
