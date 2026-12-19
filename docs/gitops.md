# From a resource to a release

The private repository contains [Chomage resources](resources/README.md). Flux installs their [custom resource definitions](../applications/chomage-crds/chart/crds/) from a separate chart. Flux applies the YAML on `main` directly to the workload namespace using the `chomage-reconcile` account, which can write only Chomage resources. The instance needs no generated branch, rewrite rules or Kustomize files.

## Chomage API definitions

Bootstrap first installs Flux and the APIs Flux needs to run. It then seeds an independent OCIRepository and HelmRelease, both named `chomage-crds` in the `chomage-crds` namespace. Bootstrap reads `Application/chomage` from the verified checkout and resolves its version to [pinned artifacts](../configuration/intent/platform.go) in the selected Registry. This works before the Application CRD, Flux Git artifact or operator exists.

Flux uses `chomage-crds-install` for this release. Its namespaced Role covers Helm storage Secrets. Its ClusterRole permits CRD creation, listing and watching, with get and update operations limited to the approved names. An admission policy restricts writes to the approved namespaced `chomage.dev` definitions and checks ownership on updates. The installer cannot delete CRDs, deploy workloads or grant permissions. Ordinary releases keep their own accounts and skip CRD installation.

On install and upgrade, [Flux CreateReplace](https://fluxcd.io/flux/components/helm/helmreleases/#controlling-the-lifecycle-of-custom-resource-definitions) creates missing definitions and updates existing ones without deleting omitted definitions. These operations run at chart installation or upgrade. A ready HelmRelease records the release outcome and does not prove that every CRD remains unchanged between upgrades.

Bootstrap waits for the pinned release before creating the instance Kustomization. An existing Kustomization can retry a blocked revision once the new API is available. To inspect each stage, run

```sh
chomage kubectl -n chomage-crds get ocirepositories,helmreleases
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
| Flux `kustomize-controller` | YAML in that artifact and live Chomage resources | Resource declarations in `chomage-apps` by default |
| Chomage Application controller | The HelmRelease derived from an [Application](resources/application.md) and the owned release's live spec | The HelmRelease spec and Application status |
| Chomage Network controller | [Network](resources/network.md#network-status) and referenced declarations against the last CLI verification | Network status. [Only the CLI changes Talos WireGuard configuration](resources/network.md#why-wireguard-changes-stay-outside-kubernetes). |
| Flux `helm-controller` | Chart and values against the installed Helm release, then rendered manifests against live resources | The Helm release and the Kubernetes objects it manages |
| Kubernetes Deployment controller | The Pod template and desired replica count against existing ReplicaSets | Which ReplicaSets run and how many replicas each should have |

For a Deployment, the ReplicaSet controller maintains the Pods. The scheduler assigns them to nodes and the kubelet starts their containers. Charts can also produce other resources such as Services or ConfigMaps.

### When changes propagate

The Git source polls `main` every minute. A push just after a poll can wait almost a minute for discovery. The interval sets the polling frequency. Scheduling and image pulls can take longer. A [new source revision](https://fluxcd.io/flux/components/kustomize/kustomizations/#interval) triggers the Kustomization without waiting for its next periodic check.

The [controllers](../applications/operator/main.go) use controller-runtime with separate work queues and namespace-scoped caches. Kubernetes watches enqueue changes and failed reconciliations retry with backoff. The Application controller watches both Applications and HelmReleases in the workload namespace. It queues the affected name on creation, update or deletion and resynchronizes every ten minutes. A [HelmRelease spec change](https://fluxcd.io/flux/components/helm/helmreleases/#interval) triggers Flux immediately, even though its normal reconciliation interval is ten minutes.

### Where to look for drift

For an ordinary Application, a direct edit to the HelmRelease spec is corrected by Chomage. An edit to the rendered Deployment is corrected by [Flux drift detection](https://fluxcd.io/flux/components/helm/helmreleases/#drift-detection), which compares the stored Helm manifest with live resources using server-side dry-run apply.

Check the first layer that has not caught up. The GitRepository shows the fetched revision, the Kustomization shows the applied revision, and the HelmRelease shows whether the installation or upgrade succeeded. A running Pod and a failed Helm release can coexist if the Pod started after Helm timed out.

```sh
chomage kubectl -n chomage-sync get gitrepositories,kustomizations
chomage kubectl -n chomage-apps get applications.chomage.dev,helmreleases
```

## Operator

Flux applies [Application/chomage](resources/application.md#reserved-application) in the workload namespace. Bootstrap owns the two system HelmReleases and waits for Git synchronization before rolling out the operator. Flux also checks the operator release's `dependsOn` reference to the CRD release. Bootstrap reconciles the image on every run. With `Cluster.spec.operator.selfUpdate` enabled, the controller can also change just that digest. Check both releases for rollout status.

```sh
chomage kubectl -n chomage-crds get helmreleases
chomage kubectl -n chomage-system get ocirepositories,helmreleases,deployments
```

## Repository access

[RepositoryApplication](resources/README.md#repositoryapplication) uses a separate bootstrap grant. Its release lives in `chomage-repository`, outside the Application controller's authority.

## Publishing

The [workflows](../.github/workflows/) build the affected operator or dashboard image and package the charts on relevant pushes to `main`. To publish, run **Build operator**, **Build dashboard** or **Build Helm charts** manually in GitHub Actions. A `v*` tag runs all three publishers. They use the workflow token and leave package visibility unchanged.

Images use `ghcr.io/<owner>/<repo>/images/<name>:sha-<commit>` for Linux amd64 and arm64. Copy the digest from the workflow summary. Charts use `ghcr.io/<owner>/<repo>/charts/<name>`. Bump the version in the chart's `Chart.yaml` before publishing a change. The workflow skips versions it can already pull.

## Registry

The initial [Registry](resources/registry.md) points to GHCR and uses anonymous pulls.

For private GHCR packages run `chomage create registry`. Keep the selected Registry name to attach a pull credential, or enter another name to create a separate Registry. If you choose a new Registry, select it with `Cluster.spec.registry`. The diff includes the credential reference and the encrypted Key.

For `ghcr.io`, you can opt into GitHub CLI setup. Chomage checks the active account and only imports a classic token with exactly `read:packages`. Otherwise it prints a [token creation link](https://github.com/settings/tokens/new?scopes=read:packages&description=Chomage%20GHCR). Create the token for that account, paste it at the hidden prompt and review the Git diff. The assisted flow checks account and scopes. Package access still depends on that account's grants.

Without `gh`, or if you decline, enter the registry username and read-only password or token manually. Leave the username blank for anonymous pulls. Credentials are bound to a single registry host.

Commit and push, then run `chomage`. Bootstrap creates pull Secrets for the controller and [Flux chart source](https://fluxcd.io/flux/components/source/helmrepositories/#secret-reference) before starting them. The separately approved repository application also gets a local pull Secret for private charts and same-host images. Use a pull token scoped to packages safe for workloads to read. A new token needs another CLI reconciliation. Changing an installed chart source or replacing an isolated repository grant requires separate review.
