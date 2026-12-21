# From a resource to a release

The private repository contains [Chomage resources](resources/README.md). Flux applies YAML from `main` directly to `chomage-apps` as `chomage-reconcile`. This account can write only Chomage resources. The instance needs no generated branch, rewrite rules or Kustomize files.

## Chomage API definitions

Bootstrap reads [Application/chomage](resources/application.md) before the Kubernetes API for Applications exists. It seeds the Git source and a digest-pinned [OCI source](https://fluxcd.io/flux/components/source/ocirepositories/) in `chomage-sync`. Three [Kustomizations](https://fluxcd.io/flux/components/kustomize/kustomizations/) use separate ServiceAccounts in that namespace.

| Kustomization | Input | Authority |
|---|---|---|
| `chomage-crds` | [Definitions](../applications/chomage/crds/) in the bundle's `crds/` directory | `chomage-crds-install` applies only approved namespaced `chomage.dev` definitions. Admission checks ownership on update. Pruning is disabled and the installer has no delete grant. |
| `chomage-platform` | [Releases](../applications/chomage/release/components/) in the same bundle's `components/` directory | `chomage-platform` manages only named HelmReleases in the authorized component namespaces. |
| `chomage` | The instance Git checkout | `chomage-reconcile` applies the declarations after the APIs are ready. |

Both the component and instance syncs depend on `chomage-crds`. Bootstrap verifies both bundle paths against the same OCI revision and the instance sync against its Git revision. A schema missing from a future bundle remains installed. Removing an API and its stored data requires a separate decision.

The [platform inventory](../integrations/flux/resources/platform.go) authorizes release placement, installers and expected Deployments. Bootstrap groups named grants and registry credentials by namespace. Operator workloads run in `chomage-system`. Only the editor gets a Git writer, in `chomage-editor`. The updater runs in `chomage-updater`. No component installer has workload access to `chomage-sync`. The component charts skip CRD installation.

```sh
chomage kubectl -n chomage-sync get gitrepositories,ocirepositories,kustomizations
chomage kubectl get crd clusteraccesses.chomage.dev
chomage kubectl get clusteraccess -A
```

## Ownership

The [ownership matrix](ownership.md) covers the whole platform. One controller's output becomes the next controller's desired state. An event tells a controller when to look. The difference between desired and observed state tells it whether to act.

```text
Git → Application → HelmRelease → Deployment → ReplicaSet → Pod
```

| Controller | What it compares | What it changes |
|---|---|---|
| Flux `source-controller` | Remote `main` and the fetched Git revision | The source artifact available to Flux |
| Bootstrap | Registries, platform trust, [Permissions](resources/permission.md) and [KubernetesAccess](resources/kubernetes-access.md) in the verified checkout | Registry approvals, source credentials, admission policies, platform, editor and Kubernetes client grants |
| Bootstrap | Workload groups and isolated client UIDs against managed namespaces and grants | Restricted workload namespaces, installers, scoped bindings and isolated runtime accounts |
| Chomage Permission controller | Permission rules and application identity against the live Role and RoleBinding | Permission status |
| Flux `kustomize-controller` | YAML in that artifact and live Chomage resources | Resource declarations in `chomage-apps` |
| Chomage Application controller | The HelmRelease derived from an [Application](resources/application.md) and the owned release's live spec | The HelmRelease spec and Application status |
| Chomage updater | [UpdatePolicy](resources/update-policy.md), approved OCI artifacts and current pins | Registry and policy status, authorized Application edits through the editor |
| Chomage Network controller | [Network](resources/network.md#status) and referenced declarations against the last CLI verification | Network status. [Only the CLI changes Talos WireGuard configuration](architecture.md#management-and-cluster-networking). |
| Flux `helm-controller` | Chart and values against the installed Helm release, then rendered manifests against live resources | The Helm release and the Kubernetes objects it manages |
| Kubernetes Deployment controller | The Pod template and desired replica count against existing ReplicaSets | Which ReplicaSets run and how many replicas each should have |

For a Deployment, the ReplicaSet controller maintains the Pods. The scheduler assigns them to nodes and the kubelet starts their containers. Charts can also produce other resources such as Services or ConfigMaps.

### When changes propagate

The Git source polls `main` every minute. A push just after a poll can wait almost a minute for discovery. The interval sets the polling frequency. Scheduling and image pulls can take longer. A [new source revision](https://fluxcd.io/flux/components/kustomize/kustomizations/#interval) triggers the Kustomization without waiting for its next periodic check.

The [controllers](../applications/chomage/operator/main.go) use controller-runtime with separate work queues and namespace-scoped caches. Kubernetes watches enqueue changes and failed reconciliations retry with backoff. The Application controller watches Applications, their HelmReleases, installer accounts, referenced Registries and Machines in `chomage-apps`. Cluster changes enqueue `Application/chomage`. The Permission controller watches Permissions and Applications. It also checks the two named RBAC objects every 30 seconds. The general cache resync interval is ten minutes. Every Application rechecks bootstrap approvals or platform delivery after 30 seconds. The updater also observes each Registry on that interval, even without an UpdatePolicy. The operator reads the instance, schema and component Kustomizations and the platform OCIRepository by name. Only delegation permits patching the digest. A [HelmRelease spec change](https://fluxcd.io/flux/components/helm/helmreleases/#interval) triggers Flux immediately, even though its normal reconciliation interval is ten minutes.

### Where to look for drift

The CLI reports ordinary [Application conditions](resources/application.md#status) after platform verification and alongside proposed bootstrap changes in a delivery plan. JSON `delivery.applications` counts `ready`, `progressing`, `blocked`, `failed` and `unknown`. Its `details` array lists each non-ready application's name, state, reason and safe message. Application status does not change the platform exit code. Consumers that previously counted all `False` conditions as failed or all `Unknown` conditions as unknown should account for the two new categories.

The CLI reports Kubernetes node readiness and Talos health independently. In JSON, `nodes[].ready` and `nodes[].healthy` can now be `null` when the evidence is inconclusive. A confirmed problem is `false`. Either prevents a healthy platform verdict.

Chomage repairs drift in an owned HelmRelease spec except for placement. A different target, storage namespace or installer blocks reconciliation to avoid a destructive move. An edit to the rendered Deployment is corrected by [Flux drift detection](https://fluxcd.io/flux/components/helm/helmreleases/#drift-detection), which compares the stored Helm manifest with live resources using server-side dry-run apply.

Check the first layer that has not caught up. The GitRepository shows the fetched revision, the Kustomization shows the applied revision, and the HelmRelease shows whether the installation or upgrade succeeded. A running Pod and a failed Helm release can coexist if the Pod started after Helm timed out.

```sh
chomage kubectl -n chomage-sync get gitrepositories,kustomizations
chomage kubectl -n chomage-apps get applications.chomage.dev,helmreleases
```

## Platform updates

**Version 7 changes workload placement and installer grants.** Pair the 7.0.0 bundle with its matching CLI. A platform self-update can deploy the new code but cannot establish new trust boundaries. Review `chomage --plan`, run `chomage` and inspect a fresh plan. Bootstrap retires obsolete provisioner access only after the old provisioner Deployment is gone.

Before upgrading from 6.x, inventory each existing HelmRelease's target, installer, storage and data. A release in its former per-Application namespace stays there. The controller reports `ReleasePlacementConflict` instead of moving it into the default group. Do not remove the old declaration until you have a verified backup and a migration plan. Removing it asks Helm to uninstall the release.

Use a fresh Application name to deploy a replacement in the intended group. Existing editor clients require a fresh name and `spec.namespace: isolated`. Move the Permission reference in a reviewed change, use `Notify` for isolated clients and run bootstrap to reconcile grants. Restore data and verify the replacement before retiring the old release. Legacy namespaces are retained. Review their data, grants and credentials separately. New installations do not adopt legacy provisioner-owned namespaces.

An [UpdatePolicy](resources/update-policy.md) can select a new platform build when bootstrap grants `Cluster.spec.updater.platform`. Changing the running platform is a separate decision.

Bootstrap creates the platform source from [Application/chomage](resources/application.md). With [`Cluster.spec.operator.selfUpdate`](resources/cluster.md#spec) disabled, running `chomage` revokes any previous delegation before applying a new digest. Enabling delegation also requires a CLI run to grant permission. The operator can then change only `spec.ref.digest` on `chomage-sync/chomage-platform`.

The operator reports `Ready=True` after Flux fetches the selected digest and both platform Kustomizations apply that artifact and pass their health checks. This works with or without operator delegation.

Before changing a digest, the operator reads the live Cluster, Registry and Application between two reads of the same completed Flux sync. It checks the source UID and resource version before patching and verifies the result. A previously authorized request can still finish as a new sync begins. For a strict handoff, [revoke delegation and verify it](recovery.md#recover-platform-delivery) before publishing a different pin. Removing the platform declaration leaves the protected releases in place and blocks bootstrap.

## Operator

With [self-update delegated](#platform-updates), the CLI checks the fetched and applied Git revisions, Cluster delegation, live Application and operator availability when the source has yet to select the requested pin. Only bootstrap can seed a missing source. An unavailable operator cannot trigger an automatic takeover.

Once the source selects the pin, check the OCI artifact and platform Kustomization. During installation, the instance sync may itself be waiting for CRDs. During a bundle health check, the platform Kustomization may have attempted the new revision while still reporting the previous applied revision. The CLI checks the CRD sync first, then the operator, editor and updater HelmReleases. It compares current generations and chart digests, then verifies the image pin, service account, controller mode and workload namespace for each component Deployment.

For both Flux and Chomage controllers, the CLI checks that the Deployment has observed its current generation and completed its rollout. All desired replicas must be updated, ready and available, with no extra or unavailable replicas. An old Pod can still serve traffic while its replacement is failing.

Inspect the rollout with

```sh
chomage kubectl -n chomage-sync get ocirepositories,kustomizations
chomage kubectl -n chomage-system get ocirepositories,helmreleases,deployments
chomage kubectl -n chomage-editor get ocirepositories,helmreleases,deployments
chomage kubectl -n chomage-updater get ocirepositories,helmreleases,deployments
```

Controller retries include the controller, namespace and resource name. Look for `err.operation` and `err.reason` in the operator logs. For example, `read-helmrelease` with `Forbidden` points to the controller's read permissions. Unrecognized errors use `Unknown`. The operator omits server messages and submitted values from retry diagnostics.

The [operator chart](../applications/chomage/operator/chart/templates/deployment.yaml) runs two single-replica Deployments with distinct ServiceAccounts. The Application and Permission controllers run together. The Network controller runs separately. On port 8081, `/livez` checks process health and `/readyz` checks that all required watch caches have synchronized. Reconciliation metrics are available on each Pod's loopback interface at `127.0.0.1:8080/metrics`.

## Application provisioning

Bootstrap derives [workload namespaces](resources/application.md#workload-identity) from the committed Applications. The default group is always available after bootstrap. To create a separate group, set `spec.namespace` on its first Application, commit, review `chomage --plan` and run `chomage`. Further Applications using that group and trusted Registries need only a Git change. Reserve the `chomage-work-` and `chomage-app-` namespace prefixes for Chomage.

The [Application controller](../applications/chomage/operator/application.go) checks the selected Registry against the live bootstrap approval and verifies the installer identity before writing the HelmRelease. The [updater](../applications/chomage/updater/registry.go) reports Registry status independently. A missing status cannot override an approval or hide a Helm failure. Flux retries failed installs and upgrades every minute. A current failure remains visible while Flux retries.

The [installer Role](../integrations/flux/resources/workload.go) is local to the workload namespace. It supports ordinary workloads, Services, disruption budgets, autoscalers, Ingresses and chart-managed ServiceAccounts in shared groups. Restricted Pod Security applies. Ordinary charts cannot grant RBAC, install CRDs or manage cluster-wide resources. Disable unsupported chart features or arrange independently administered infrastructure before installation. The installer cannot delete PVCs directly. Review claim retention, StatefulSet lifecycle and storage backups before relying on an uninstall.

Removing an Application from Git lets Kubernetes collect the owned HelmRelease. Flux uninstalls the release using the existing installer. After the last release leaves a non-default group, run bootstrap to retire that group's installer and grants. Bootstrap retains the namespace. Review any remaining data before reusing a group name.

## Repository access

Bootstrap projects the reader and writer into the isolated `chomage-editor` namespace. Only the [editor](../applications/chomage/editor/) publishes changes from the cluster. The [client Role](../applications/chomage/editor/README.md#permissions) grants access to Git declarations independently of live Kubernetes objects. The editor checks native RBAC before publishing. Only bootstrap translates [Permission](resources/permission.md) declarations into live grants. The Application and Permission controllers have read-only access to the editor bindings. Admission ties each HelmRelease to its own installer, target and Helm storage namespace. [Application updates](resources/application.md#workload-identity) retain the existing grants. Only the editor publishes the updater’s transactions. Infrastructure reconciliation reads Git.

**Selecting a platform bundle selects the code holding Git write access.** Delegating self-update authorizes the operator to install the editor from the Git-selected bundle. Review bundle provenance and the writer's repository scope before enabling it.

## Publishing

[Build Chomage](../.github/workflows/ci.yml) runs on pushes to `main`. Its summary shows image builds, chart reuse and the verified bundle digest. Expand the render groups in the publication job to inspect the Helm resources with representative namespaces. Publication never edits the instance or contacts a cluster.

| Reference under `ghcr.io/<owner>/<repo>/releases/chomage` | Meaning |
| --- | --- |
| `main` | Latest verified development bundle. Several builds can share the same candidate version. |
| `sha-<commit>` | The exact bundle produced for a platform change. |
| `X.Y.Z` | A manually promoted stable build. Initial release discovery considers only these tags. |

[Build planning](../.github/platform.py) hashes each component's tracked Go sources, module files, Go version, Makefile and runtime Dockerfile. Add new local package dependencies to `image_paths` or `PACKAGES`. CI runs the same `make editor`, `make operator` and `make updater` targets as local builds in a checkout containing only the selected inputs, excluding tests.

Native Linux amd64 and arm64 jobs each share one Go module and compilation cache across the missing components. Docker receives only the compiled binary as its build context. Each runner pushes by digest, then the publish job combines those digests and verifies both platforms before pinning the index. Images use `src-<hash>` tags. Platform chart versions are derived from each chart's Git tree at packaging time. A missing component is built once, then reused by digest. An inaccessible registry stops publication. Keep the referenced images, charts and bundles when setting retention rules.

Changes to [API definitions](../applications/chomage/crds/), [release templates](../applications/chomage/release/) or the [candidate version](../applications/chomage/VERSION) can produce a new bundle without rebuilding components. Unchanged platform inputs skip publication. CI verifies both image architectures, pulls the packaged charts, renders them with the resolved image digests, then pulls and compares the Flux bundle before advancing `main`.

### Promote a stable build

1. Choose a successful **Build Chomage** run and review the published digest and candidate version.
2. Run [Promote Chomage release](../.github/workflows/release.yml) on `main` with that exact digest and version. Promotion verifies the commit tag and version and adds the stable tag to the same artifact. A different digest cannot replace an existing stable version.
3. Set `applications/chomage/VERSION` to the next intended version when starting the next release. To upgrade an existing instance, review and commit the selected version and digest in its Application.

## Registry

An Application names its Registry in `spec.package.registry`. The pull location is the Registry repository prefix followed by `/` and `spec.package.name`. The path includes every subdirectory. For example, `charts/http` and `releases/chomage` are distinct paths under the same prefix.

The initial [Registry](resources/registry.md) points to `ghcr.io/theking90000/chomage`. For a mirror, set its repository prefix in Git before selection. Initialization does not contact the registry.

Run `chomage create registry` and accept the Cluster’s selected Registry name. With a private pull credential, the editor lists all tags under `<prefix>/releases/chomage` over HTTPS. It tries stable `MAJOR.MINOR.PATCH` tags in descending numeric order, resolving each tag once. It verifies the manifest and Flux layer by digest and checks the bundle for the complete set of API definitions, the three expected HelmReleases with inline OCI sources, scoped installers and pinned chart and image digests. This is a structural check. It cannot prove publisher trust, child artifact access or runtime compatibility. There is no CLI version matrix.

Discovery skips a readable bundle if a chart source or release is suspended, a release references a chart outside its namespace or an expected API is missing. A failed listing, denied read, digest mismatch or unreadable archive stops the edit. Review the release and any new credential reference and encrypted Key in one diff. On retry the editor reuses the existing credential. It writes the selected Registry name and `releases/chomage` into the initial Application. An existing Application keeps its package, version and digest. Subsequent reads use its declared location. A delegated digest update requires the same source URL. Changing an installed platform source requires a separate bootstrap review.

For `ghcr.io`, you can opt into GitHub CLI setup. Chomage checks the active account and only imports a classic token with exactly `read:packages`. Otherwise it prints a [token creation link](https://github.com/settings/tokens/new?scopes=read:packages&description=Chomage%20GHCR). Create the token for that account, paste it at the hidden prompt and review the Git diff. The assisted flow checks account and scopes. Package access still depends on that account's grants.

Without `gh`, or if you decline, enter the registry username and read-only password or token manually. Credentials are bound to one host. The token service must use that same host. Leave the username blank to defer selection or use anonymous pulls. Run the editor later with a credential or commit a [handwritten pin](resources/application.md) for a public registry.

Run `chomage` to establish each declared [Registry](resources/registry.md) before first use. Bootstrap approves the repository prefix and credential reference and creates a dedicated pull Secret for private access. Each HelmRelease declares its own [OCI chart template](https://fluxcd.io/flux/components/helm/helmreleases/#chart-template). Use a read-only chart pull token. Configure private workload image pulls separately through the chart. A new token needs another CLI reconciliation. Changing an installed chart source requires separate review.
