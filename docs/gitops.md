# From a resource to a release

Bootstrap installs the [namespaced CRDs](../applications/flux/resources.go) and configures Flux to apply the instance's `*.yaml` documents on `main` directly into the workload namespace. Keep the existing filenames, directories and multi-document streams. Flux generates its build in memory. The repository needs no Kustomize files, generated branch or rewrite rules.

## Enable the Application controller

For an existing core installation, run `chomage --plan` and `chomage` with its existing configuration first. This switches the original core binding to the new APIs and lets Flux prune the old version ConfigMap. Bootstrap refuses to adopt previously installed Helm releases.

Build the operator from the product checkout. Choose a registry location the cluster can pull from. The following example uses Podman and publishes only the operator image.

```sh
make operator
image=registry.example.org/team/chomage-operator
podman build --ignorefile applications/operator/Dockerfile.dockerignore -f applications/operator/Dockerfile -t "$image:dev" .
podman push --digestfile bin/operator.digest "$image:dev"
printf 'operatorImage: %s@%s\n' "$image" "$(cat bin/operator.digest)"
```

Add the resulting `operatorImage` line and `charts` to the existing Cluster spec. Commit and push, then run `chomage` in the instance checkout. Bootstrap installs the controller in the sync namespace with a Role in the workload namespace. The image must be pinned by digest. A core installation without applications needs neither a registry nor the operator.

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
