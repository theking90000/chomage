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

For private GHCR packages run `chomage create registry`. Keep the selected Registry name to attach a pull credential, or enter another name to create a separate Registry. If you choose a new Registry, select it with `Cluster.spec.registry`. The diff includes the credential reference and the encrypted Key.

For `ghcr.io`, you can opt into GitHub CLI setup. Chomage checks the active account and only imports a classic token with exactly `read:packages`. Otherwise it prints a [token creation link](https://github.com/settings/tokens/new?scopes=read:packages&description=Chomage%20GHCR). Create the token for that account, paste it at the hidden prompt and review the Git diff. The assisted flow checks account and scopes. Package access still depends on that account's grants.

Without `gh`, or if you decline, enter the registry username and read-only password or token manually. Leave the username blank for anonymous pulls. Credentials are bound to a single registry host.

Commit and push, then run `chomage`. Bootstrap creates pull Secrets for the controller and [Flux chart source](https://fluxcd.io/flux/components/source/helmrepositories/#secret-reference) before starting them. The separately approved repository application also gets a local pull Secret for private charts and same-host images. Use a pull token scoped to packages safe for workloads to read. A new token needs another CLI reconciliation. Changing an installed chart source or replacing an isolated repository grant requires separate review.

## Operator

`chomage init` includes the following ordinary Application. Its name and package are reserved for bootstrap.

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: chomage-operator
spec:
  package: operator
  version: 1.0.0
  values:
    image:
      digest: sha256:c256733c0ce0d5b6c59ebedac636dbf474b2261beeb8369921e83d5d290eefdc
```

Bootstrap verifies the version and image against the release trusted by this CLI. It pins the [chart](../applications/operator/chart/) by OCI digest and creates the HelmRelease in `chomage-system`. A registry mirror must serve the same artifacts. A different operator build requires a CLI that trusts it.

Bootstrap creates both ServiceAccounts and their RBAC. Helm manages the Deployment and release storage. The operator can reconcile releases only in the workload namespace. It skips its own Application. Deleting that declaration cannot garbage-collect the platform release. Run `chomage` to recreate a missing HelmRelease.

```sh
chomage kubectl -n chomage-system get ocirepositories,helmreleases,deployments
```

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

For ordinary workloads the Application's Ready condition reflects the observed HelmRelease generation. Inspect HelmRelease conditions for rollout details. A successful Flux Kustomization means the declarations were applied, independently of chart readiness.

Machine, RetiredMachine, Network, NetworkMember, ClusterMember, Tunnel and Cluster remain inputs to privileged CLI operations. Key resources contain encrypted material in both the Flux artifact and Kubernetes. Restrict access to both. The operator does not decrypt keys or provision machines.

## Repository access

[RepositoryApplication](../applications/dashboard/examples/) is a separate kind. Flux mirrors its declaration. Bootstrap still requires the separate Git grant and creates its reviewed, digest-pinned HelmRelease directly in `chomage-repository`. The ordinary operator cannot manage that namespace. Changes to a protected release require a separate review. Removing its declaration does not uninstall it or revoke credentials. Bootstrap reports retained access for explicit cleanup.
