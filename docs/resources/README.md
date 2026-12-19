# Instance resources

A resource describes what should exist. Its identity is **`kind` + `metadata.name`**. Its `spec` holds the desired configuration. References use resource names. Moving a document between files preserves its identity.

Write `chomage.dev/v1` documents in any ordinary `*.yaml` file on `main`. Separate documents with `---`. File order and directory layout do not determine dependencies.

| Resource | What it declares |
|---|---|
| [Cluster](#cluster) | Kubernetes network, platform versions, Git source and selected Registry |
| [Machine](machine.md) | A server and its initial SSH address |
| [ClusterAccess](network.md#clusteraccess) | Additional control plane APIs a NetworkMember may reach |
| [ClusterMember](network.md#clustermember) | The role of a Machine in a Cluster |
| [Network](network.md) | A private WireGuard subnet |
| [NetworkMember](network.md#networkmember) | A participant's address, endpoint, routes and Key on a Network |
| [Key](key.md) | One encrypted credential |
| [Registry](registry.md) | Where to fetch charts and images, with an optional pull credential |
| [Application](application.md) | A named Helm installation with chart version and values |
| [RepositoryApplication](#repositoryapplication) | A protected application with approved Git access |
| [RetiredMachine](#retiredmachine) | The identity of a withdrawn server |

## Reconciliation

Git holds the desired state. Each controller reads the resources it manages, compares them with the desired state and corrects differences within its permissions. A change to either side can trigger the same comparison. Runtime observations and progress stay out of Git.

**On demand**, `chomage` reconciles machines, networking, credentials and the initial platform. **Continuously**, Flux applies the declarations from Git and the Application controller manages ordinary releases. A Machine appearing in Kubernetes does not install a server. An ordinary Application appearing there is enough to start delivery.

For example, a Machine can exist on its own. A ClusterMember gives it a role and a NetworkMember gives it connectivity. The references express the desired relationships regardless of which document appears first.

See the [ownership matrix](../ownership.md), [how the controllers cooperate](../gitops.md#ownership) and [what a change to an Application does](application.md).

## Cluster

The single Cluster names the instance, its Git repository and the versions bootstrap should run. `chomage init` generates it.

```yaml
apiVersion: chomage.dev/v1
kind: Cluster
metadata:
  name: workshop
spec:
  repository: ssh://git@git.example.org/team/workshop.git
  registry: chomage
  talos: v1.14.8
  kubernetes: v1.37.1
  flux: v2.10.2
```

| Field in `spec` | Meaning |
|---|---|
| `repository` | Canonical SSH URL for the private instance. Bootstrap and Flux use the same `main` branch. |
| `network` | Name of the [Network](network.md#multiple-networks-and-lan-routes) used by Kubernetes and recovery. Implicit with one Network, required with several. |
| `talos`, `kubernetes`, `flux` | Exact target versions. A version difference can require operator intervention. |
| `operator.selfUpdate` | Defaults to `false`. Run bootstrap to grant or revoke [automatic bundle updates](application.md#updating-chomage). |
| `registry` | Select a Registry by name for the operator and application charts. Omit `charts` when selecting a Registry. |
| `syncNamespace`, `workloadNamespace` | Omit these fields to use `chomage-sync` and `chomage-apps`. Explicit names must be nonempty and distinct. Reserve `chomage-system` for the operator and `chomage-repository` for the protected client. |

CA fingerprints come from the encrypted signers. Chomage reads the cluster identity from the authenticated Kubernetes API.

## Key

Init writes [Key resources](key.md) in a single YAML stream. Use `chomage recovery check` to display the public SSH keys again.

## Application

An [Application](application.md) selects a package, version and optional values. Omit `spec.digest` on ordinary Applications. Only [Application/chomage](application.md#reserved-application) uses it to pin the OCI bundle that supplies the CRD and operator releases.

## RepositoryApplication

One protected application can use Git. The [dashboard example](../../applications/chomage/dashboard/examples/console.yaml) adds `spec.access` (`read` or `write`) and `spec.chartDigest`. Replace the example digests with actual OCI chart and image digests. Pin the image with `spec.values.image.repository` and `digest`. Set an explicit `values.resources.requests.memory` in Mi. Optional values are `scratchSize` and `tolerateControlPlane`. A worker is required unless you explicitly tolerate the control plane. Choose a name of at most 48 characters, unique across both application kinds.

Treat the committed access level as an explicit grant. During a master session bootstrap [rechecks the revision, chart and isolation](../../integrations/flux/delivery/) before creating the digest-pinned release in `chomage-repository`. There is no additional prompt.

Removing this declaration leaves the protected release and its Git grant in place. During delivery, both `chomage --plan` and `chomage` flag retained access even when other GitOps resources need repair. Verify that the release has stopped, revoke any dedicated writer at the Git host and review the isolated credentials and roles.

## RetiredMachine

```yaml
apiVersion: chomage.dev/v1
kind: RetiredMachine
metadata:
  name: old-worker
spec:
  uuid: 1e4dcdd2-5c0b-46c1-8d85-deb5f670c475
```

Use the former name and hardware UUID. Both must be absent from the active inventory. A complete authenticated Kubernetes node list without the name or UUID requires no retirement work. A surviving UUID, a reused name or incomplete evidence blocks reconciliation. Verify the node identities, data, drain, membership and quorum before proceeding. The declaration grants no permission to erase a disk or remove a voter.

## Editing and validation

The optional `chomage create` editors for `machine`, `network`, `networkmember`, `clustermember`, `clusteraccess` and `registry` show the Git diff before committing and pushing. You can also edit, commit and push the YAML directly.

Run `chomage --validate` from the instance directory. It checks all resource documents together and requires no password. Run `chomage recovery check` to verify the encrypted contents. Use `chomage --plan` for a read-only preview. Commit reviewed changes before running `chomage`.

Keep an optional `README.md` at the root. Use ordinary paths and the exact `.yaml` extension for files only. A directory ending in `.yaml` can cause Flux to include every file beneath it, so choose a different directory name. Put each `---` separator on a line of its own. Hidden paths, symbolic links, Kustomize files, source filters and Kubernetes manifests do not belong in the instance. The product owns those deployment details. Names use lowercase letters, digits and hyphens, starting with a letter and ending with a letter or digit.

## Historical inputs

Encrypted instances require a Cluster repository. Omit `Cluster.spec.trust`, including empty mappings, and put each role on a [ClusterMember](network.md#clustermember). Declare [NetworkMembers](network.md) with explicit addresses and keys. Live installation and recovery require a management Network with a reachable control plane endpoint and a private recovery peer. Bootstrap derives the WireGuard interfaces in memory.

The [schema chart](../../applications/chomage/crds/chart/crds/) reserves the old trust and inline Machine role fields and retains the Tunnel API so an upgrade preserves stored data. Validation rejects new declarations using them, including requests from clients that allow unknown fields to be pruned. These rules take effect in Kubernetes when the corresponding chart is installed. A CLI upgrade alone leaves the running API unchanged.

Before upgrading a historical instance, preserve a trusted copy of its resources and encrypted credentials. Verify the signing roots, machine identities, peer keys, addresses, endpoints, routes and source restrictions. Review the equivalent declarations and firewall policy before changing Git or allowing Flux to prune obsolete objects. If the identities or access restrictions cannot be preserved, stop for manual review. There is no automatic conversion, credential rotation or lease allocation.

The unkeyed [offline fixture](../../tests/fixtures/offline/chomage.yaml) can still carry synthetic trust and inline roles. The offline loader can also read a single historical Tunnel with explicit peers, separate from Network declarations. These formats provide no live authority.
