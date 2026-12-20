# From a resource to a release

The private repository contains [Chomage resources](resources/README.md). Flux installs their [custom resource definitions](../applications/chomage/crds/chart/crds/) from a separate chart. Flux applies the YAML on `main` directly to the workload namespace using the `chomage-reconcile` account, which can write only Chomage resources. The instance needs no generated branch, rewrite rules or Kustomize files.

## Chomage API definitions

Bootstrap reads [Application/chomage](resources/application.md) before its Kubernetes API exists. It creates an OCIRepository and Kustomization named `chomage-platform` in `chomage-system`. The [OCI source](https://fluxcd.io/flux/components/source/ocirepositories/) fetches the Git-pinned bundle. The [Kustomization](https://fluxcd.io/flux/components/kustomize/kustomizations/) supplies the registry prefix and workload namespace, adds pull references for a private registry and reconciles the CRD, operator and editor chart sources and releases. Its account can apply only the named objects in their dedicated namespaces.

Flux uses `chomage-crds-install` for this release. Its namespaced Role covers Helm storage Secrets. Its ClusterRole permits CRD creation, listing and watching, with get and update operations limited to the approved names. An admission policy restricts writes to the approved namespaced `chomage.dev` definitions and checks ownership on updates. The installer cannot delete CRDs, deploy workloads or grant permissions. Ordinary releases keep their own accounts and skip CRD installation.

On install and upgrade, [Flux CreateReplace](https://fluxcd.io/flux/components/helm/helmreleases/#controlling-the-lifecycle-of-custom-resource-definitions) creates missing definitions and updates existing ones without deleting omitted definitions. These operations run at chart installation or upgrade. A ready HelmRelease records the release outcome and does not prove that every CRD remains unchanged between upgrades.

An installer policy may still allow updates to definitions owned by this instance's bootstrap. Once every installed definition has both Flux Helm ownership labels for `chomage-crds/chomage-crds`, `chomage --plan` proposes removing that exception. A confirmed missing definition remains eligible for creation. Bootstrap rechecks the binding and ownership before conditionally patching the validation expression, then reads the policy back. It never grants itself ownership of a definition or deletes the policy to replace it.

If inspection fails, check `chomage kubectl get validatingadmissionpolicy chomage-crds-install -o yaml --show-managed-fields` and the reported CRD's labels. An incomplete ownership handoff, unreadable definition, unrelated policy change or foreign manager requires review. Resolve the ownership issue before retrying.

The platform sync is created first. The instance sync can retry while Helm installs the APIs. Check the two revisions independently.

```sh
chomage kubectl -n chomage-crds get ocirepositories,helmreleases
chomage kubectl -n chomage-editor get ocirepositories,helmreleases,deployments
chomage kubectl get crd clusteraccesses.chomage.dev
chomage kubectl -n chomage-sync get kustomizations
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
| Bootstrap | Registries, platform trust and [Permissions](resources/permission.md) in the verified checkout | Chart sources, source credentials, admission policies, platform and editor grants |
| Chomage provisioner | Application UID, trusted Registry and existing installer | Restricted namespace, installer and runtime accounts, installer binding and image pull Secret |
| Chomage Permission controller | Permission rules and application identity against the live Role and RoleBinding | Permission status |
| Flux `kustomize-controller` | YAML in that artifact and live Chomage resources | Resource declarations in `chomage-apps` by default |
| Chomage Application controller | The HelmRelease derived from an [Application](resources/application.md) and the owned release's live spec | The HelmRelease spec and Application status |
| Chomage Network controller | [Network](resources/network.md#status) and referenced declarations against the last CLI verification | Network status. [Only the CLI changes Talos WireGuard configuration](architecture.md#management-and-cluster-networking). |
| Flux `helm-controller` | Chart and values against the installed Helm release, then rendered manifests against live resources | The Helm release and the Kubernetes objects it manages |
| Kubernetes Deployment controller | The Pod template and desired replica count against existing ReplicaSets | Which ReplicaSets run and how many replicas each should have |

For a Deployment, the ReplicaSet controller maintains the Pods. The scheduler assigns them to nodes and the kubelet starts their containers. Charts can also produce other resources such as Services or ConfigMaps.

### When changes propagate

The Git source polls `main` every minute. A push just after a poll can wait almost a minute for discovery. The interval sets the polling frequency. Scheduling and image pulls can take longer. A [new source revision](https://fluxcd.io/flux/components/kustomize/kustomizations/#interval) triggers the Kustomization without waiting for its next periodic check.

The [controllers](../applications/chomage/operator/main.go) use controller-runtime with separate work queues and namespace-scoped caches. Kubernetes watches enqueue changes and failed reconciliations retry with backoff. The Application controller watches Applications, their HelmReleases and referenced Machines in the workload namespace. Cluster changes enqueue `Application/chomage`. The Permission controller watches Permissions, Applications and Cluster changes. It also checks the two named RBAC objects every 30 seconds. The general cache resync interval is ten minutes. The platform Application also requeues after 30 seconds to check the grant and correct delegated source drift. The operator has only named get access to the instance Kustomization and, while delegated, named get and patch access to the platform OCIRepository. A [HelmRelease spec change](https://fluxcd.io/flux/components/helm/helmreleases/#interval) triggers Flux immediately, even though its normal reconciliation interval is ten minutes.

### Where to look for drift

After verifying platform delivery, the CLI reports ordinary Application conditions separately. `delivery.applications` in JSON counts ready, failed and unknown declarations. Missing, stale, unreadable or still converging Applications count as unknown. These counts describe the controller's observations of the declared releases. They do not change the platform exit code. The platform has its own delivery checks.

For an ordinary Application, a direct edit to the HelmRelease spec is corrected by Chomage. An edit to the rendered Deployment is corrected by [Flux drift detection](https://fluxcd.io/flux/components/helm/helmreleases/#drift-detection), which compares the stored Helm manifest with live resources using server-side dry-run apply.

Check the first layer that has not caught up. The GitRepository shows the fetched revision, the Kustomization shows the applied revision, and the HelmRelease shows whether the installation or upgrade succeeded. A running Pod and a failed Helm release can coexist if the Pod started after Helm timed out.

```sh
chomage kubectl -n chomage-sync get gitrepositories,kustomizations
chomage kubectl -n chomage-apps get applications.chomage.dev,helmreleases
```

## Platform updates

Bootstrap creates the platform source from [Application/chomage](resources/application.md). With [`Cluster.spec.operator.selfUpdate`](resources/cluster.md#spec) disabled, running `chomage` revokes any previous delegation before applying a new digest. Enabling delegation also requires a CLI run to grant permission. The operator can then change only `spec.ref.digest` on `chomage-system/chomage-platform`.

The operator reads the live Cluster, Registry and Application between two reads of the same completed Flux sync. It checks the source UID and resource version before patching and verifies the result. A previously authorized request can still finish as a new sync begins. For a strict handoff, [revoke delegation and verify it](recovery.md#recover-platform-delivery) before publishing a different pin. Removing the platform declaration leaves the protected releases in place and blocks bootstrap.

## Operator

With [self-update delegated](#platform-updates), the CLI checks the fetched and applied Git revisions, Cluster delegation, live Application and operator availability when the source has yet to select the requested pin. Only bootstrap can seed a missing source. An unavailable operator cannot trigger an automatic takeover.

Once the source selects the pin, check the OCI artifact and platform Kustomization. During installation, the instance sync may itself be waiting for CRDs. During a bundle health check, the platform Kustomization may have attempted the new revision while still reporting the previous applied revision. The CLI checks the CRD chart and release first, then the operator and editor charts and releases. It compares current generations and chart digests, then verifies the image pin, service account, controller mode and workload namespace for each operator Deployment.

For both Flux and Chomage controllers, the CLI checks that the Deployment has observed its current generation and completed its rollout. All desired replicas must be updated, ready and available, with no extra or unavailable replicas. An old Pod can still serve traffic while its replacement is failing.

Inspect the rollout with

```sh
chomage kubectl -n chomage-crds get helmreleases
chomage kubectl -n chomage-system get ocirepositories,kustomizations,helmreleases,deployments
```

Controller retries include the controller, namespace and resource name. Look for `err.operation` and `err.reason` in the operator logs. For example, `read-helmrelease` with `Forbidden` points to the controller's read permissions. Unrecognized errors use `Unknown`. The operator omits server messages and submitted values from retry diagnostics.

The [operator chart](../applications/chomage/operator/chart/templates/deployment.yaml) uses one image for three single-replica Deployments with distinct ServiceAccounts. The Application and Permission controllers run together. Network and provisioning each have their own process. Provisioning uses the Recreate rollout strategy to stop the previous worker before starting its replacement. On port 8081, `/livez` checks process health and `/readyz` checks that all required watch caches have synchronized. Reconciliation metrics are available on each Pod's loopback interface at `127.0.0.1:8080/metrics`.

## Application provisioning

The [provisioner](../applications/chomage/operator/provision.go) watches Applications and installer accounts in the declaration namespace. It checks the Registry against the bootstrap-owned HelmRepository and any named private login. It prepares the [workload identity](resources/application.md#workload-identity) and marks the installer ready for the current Application UID and Registry revision. The Application controller waits for this signal before writing a HelmRelease.

Bootstrap verifies admission with two namespace dry runs before granting provisioning access. Kubernetes RBAC permits binding only the `chomage-application-installer` ClusterRole. [Admission](../integrations/flux/resources/provisioner_admission.go) checks the resource shape, owner, namespace and exact installer subject. Provisioning cannot create Roles, bind editor permissions, request ServiceAccount tokens or delete namespaces.

Reserve the `chomage-app-` namespace prefix and the Secret name `chomage-application-pull` for Chomage. Admission constrains writes. Kubernetes RBAC allows this trusted controller to get namespaces and ServiceAccounts, and to get that exact Secret name and the `chomage-release` RoleBinding across namespaces. Source logins are restricted to individually named Secrets in the declaration namespace.

The provisioner rechecks active identities every minute. After deletion it waits for the HelmRelease to disappear so Helm can still uninstall. It removes the installer account last so cleanup can resume after a restart. To diagnose a prolonged `WaitingForInstaller`, check the application and controller logs.

```sh
chomage kubectl -n chomage-apps describe application welcome
chomage kubectl -n chomage-system logs deployment/chomage-operator-provision
```

## Repository access

Bootstrap projects the reader and writer into the isolated `chomage-editor` namespace. Only the [editor](../applications/chomage/editor/) publishes changes from the cluster. The [client Role](../applications/chomage/editor/README.md#permissions) grants access to Git declarations independently of live Kubernetes objects. The editor checks native RBAC before publishing. Only bootstrap translates [Permission](resources/permission.md) declarations into live grants. The Application and Permission controllers have read-only access to the editor bindings. Admission ties each HelmRelease to its own installer, target and Helm storage namespace. [Application updates](resources/application.md#workload-identity) retain the existing grants. Reconciliation never edits Git.

**Selecting a platform bundle selects the code holding Git write access.** Delegating self-update authorizes the operator to install the editor from the Git-selected bundle. Review bundle provenance and the writer's repository scope before enabling it.

## Publishing

[Build Chomage](../.github/workflows/ci.yml) runs on pushes to `main`. Its summary shows image builds, chart reuse and the verified bundle digest. Expand the render groups in the publication job to inspect the Helm resources with representative namespaces. Publication never edits the instance or contacts a cluster.

| Reference under `ghcr.io/<owner>/<repo>/releases/chomage` | Meaning |
| --- | --- |
| `main` | Latest verified development bundle. Several builds can share the same candidate version. |
| `sha-<commit>` | The exact bundle produced for a platform change. |
| `X.Y.Z` | A manually promoted stable build. Initial release discovery considers only these tags. |

[Build planning](../.github/platform.py) hashes tracked files selected by each image's Dockerfile and adjacent ignore file, including the module files. Keep image allowlists explicit and test exclusions last. Images use `src-<hash>` tags. Platform chart versions are derived from each chart's Git tree at packaging time. A missing component is built once, then reused by digest. An inaccessible registry stops publication. Keep the referenced images, charts and bundles when setting retention rules.

Changes to [release templates](../applications/chomage/release/) or the [candidate version](../applications/chomage/VERSION) can produce a new bundle without rebuilding components. Unchanged platform inputs skip publication. CI verifies both image architectures, pulls the packaged charts, renders them with the resolved image digests, then pulls and compares the Flux bundle before advancing `main`.

### Promote a stable build

1. Choose a successful **Build Chomage** run and review the published digest and candidate version.
2. Run [Promote Chomage release](../.github/workflows/release.yml) on `main` with that exact digest and version. Promotion verifies the commit tag and version and adds the stable tag to the same artifact. A different digest cannot replace an existing stable version.
3. Set `applications/chomage/VERSION` to the next intended version when starting the next release. To upgrade an existing instance, review and commit the selected version and digest in its Application.

## Registry

An Application names its Registry in `spec.package.registry`. The pull location is the Registry repository prefix followed by `/` and `spec.package.name`. The path includes every subdirectory. For example, `charts/http` and `releases/chomage` are distinct paths under the same prefix.

The initial [Registry](resources/registry.md) points to `ghcr.io/theking90000/chomage`. For a mirror, set its repository prefix in Git before selection. Initialization does not contact the registry.

Run `chomage create registry` and accept the Cluster’s selected Registry name. With a private pull credential, the editor lists all tags under `<prefix>/releases/chomage` over HTTPS. It tries stable `MAJOR.MINOR.PATCH` tags in descending numeric order, resolving each tag once. It verifies the manifest and Flux layer by digest and checks the bundle for the three named chart sources, matching HelmReleases, scoped installers and pinned chart and image digests. This is a structural check. It cannot prove publisher trust, child artifact access or runtime compatibility. There is no CLI version matrix.

Discovery skips a readable bundle if a chart source or release is suspended, a release references a chart outside its namespace or the CRD installer would skip creating the APIs. A failed listing, denied read, digest mismatch or unreadable archive stops the edit. Review the release and any new credential reference and encrypted Key in one diff. On retry the editor reuses the existing credential. It writes the selected Registry name and `releases/chomage` into the initial Application. An existing Application keeps its package, version and digest. Subsequent reads use its declared location. A delegated digest update requires the same source URL. Changing an installed platform source requires a separate bootstrap review.

For `ghcr.io`, you can opt into GitHub CLI setup. Chomage checks the active account and only imports a classic token with exactly `read:packages`. Otherwise it prints a [token creation link](https://github.com/settings/tokens/new?scopes=read:packages&description=Chomage%20GHCR). Create the token for that account, paste it at the hidden prompt and review the Git diff. The assisted flow checks account and scopes. Package access still depends on that account's grants.

Without `gh`, or if you decline, enter the registry username and read-only password or token manually. Credentials are bound to one host. The token service must use that same host. Leave the username blank to defer selection or use anonymous pulls. Run the editor later with a credential or commit a [handwritten pin](resources/application.md) for a public registry.

Run `chomage` to establish each declared [Registry](resources/registry.md) before first use. Bootstrap creates a [Flux chart source](https://fluxcd.io/flux/components/source/helmrepositories/#secret-reference) with that Registry name and a dedicated pull Secret for private access. Applications using the same Registry share the source. Use a pull token scoped to packages safe for workloads to read. A new token needs another CLI reconciliation. Changing an installed chart source requires separate review.
