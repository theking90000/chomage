# From a resource to a release

Bootstrap installs the [namespaced CRDs](../applications/flux/resources.go) and configures Flux to apply the instance's `*.yaml` documents on `main` directly into the workload namespace. Keep the existing filenames, directories and multi-document streams. Flux generates its build in memory. The repository needs no Kustomize files, generated branch or rewrite rules.

## Publishing

The [workflows](../.github/workflows/) build the affected operator or dashboard image and package the charts on relevant pushes to `main`. To publish, run **Build operator**, **Build dashboard** or **Build Helm charts** manually in GitHub Actions. A `v*` tag runs all three publishers. They use the workflow token and leave package visibility unchanged.

Images use `ghcr.io/<owner>/<repo>/images/<name>:sha-<commit>` for Linux amd64 and arm64. Copy the digest from the workflow summary. Charts use `ghcr.io/<owner>/<repo>/charts/<name>`. Bump the version in the chart's `Chart.yaml` before publishing a change. The workflow skips versions it can already pull.

## Registry

Every installation includes the Application controller. `chomage init` creates this Registry and selects it in the Cluster. It requests no credentials and assumes public packages.

```yaml
apiVersion: chomage.dev/v1
kind: Registry
metadata: {name: chomage}
spec:
  repository: ghcr.io/theking90000/chomage
```

The Cluster pins the operator image by its multi-platform digest in `spec.operatorDigest`. Bootstrap checks that the controller becomes available even when no Applications are present.

To use a private source, run `chomage create registry` and choose a different name such as `private`. For private packages use a read-only account with access to the selected packages. For [GHCR](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry#authenticating-to-the-container-registry), enter the username and a classic token with `read:packages` at the hidden prompt. The editor adds the Registry and its encrypted Key together. The credential is bound to the registry host. Set `Cluster.spec.registry` to `private` in Git and keep the operator version from init if the same image is available there. Omit `charts` and `operatorImage` when selecting a Registry.

Commit and push, then run `chomage`. Bootstrap creates pull Secrets for the controller and [Flux chart source](https://fluxcd.io/flux/components/source/helmrepositories/#secret-reference) before starting them. The separately approved repository application also gets a local pull Secret for private charts and same-host images. Use a pull token scoped to packages safe for workloads to read. A new token needs another CLI reconciliation. Changing an installed chart source or replacing an isolated repository grant requires separate review.

## Example Application

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: welcome
spec:
  package: http
  version: 1.0.0
  values:
    message: Hello from Git
```

This document selects a chart. The chart defines its own values, dependencies, health checks and workload resources. The chart source is configured once through `Cluster.spec.charts`, an HTTPS or OCI repository. Publish the exact chart version there before enabling the application. This checkout contains source code and examples. Private chart publication and pull credentials require separate provisioning.

## Ownership

Flux checks the Git source every minute and applies new revisions using the dedicated `chomage-reconcile` account. Its access is limited to the Chomage custom resources. Git holds the resource specs. The application controller writes only Application status and its own HelmReleases.

The [operator](../applications/operator/) watches Applications and HelmReleases. It chooses the fixed chart source and service account and copies only package, version and values. Flux Helm performs the rollout. Removing the Application lets Kubernetes collect the owned HelmRelease. A same-name foreign release blocks reconciliation. The operator needs no Secret access, Git key or age identity.

```sh
chomage kubectl api-resources --api-group=chomage.dev
chomage kubectl -n chomage-apps get applications.chomage.dev,helmreleases.helm.toolkit.fluxcd.io
chomage kubectl -n chomage-apps describe application.chomage.dev welcome
```

An Application's Ready condition reflects the observed HelmRelease generation. Inspect HelmRelease conditions for rollout details. A successful Flux Kustomization means the declarations were applied, independently of chart readiness.

Machine, RetiredMachine, Network, NetworkMember, ClusterMember, Tunnel and Cluster remain inputs to privileged CLI operations. Key resources contain encrypted material in both the Flux artifact and Kubernetes. Restrict access to both. The operator does not decrypt keys or provision machines.

## Repository access

[RepositoryApplication](../applications/dashboard/examples/) is a separate kind. Flux mirrors its declaration. Bootstrap still requires the separate Git grant and creates its reviewed, digest-pinned HelmRelease directly in `chomage-repository`. The ordinary operator cannot manage that namespace. Changes to a protected release require a separate review. Removing its declaration does not uninstall it or revoke credentials. Bootstrap reports retained access for explicit cleanup.
