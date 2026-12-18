# From a resource to a release

The private repository holds Chomage resources on `main`. Bootstrap owns the Git reader, namespaces, initial controller installation and a small set of platform objects. [Flux](https://fluxcd.io/flux/components/kustomize/kustomizations/) then watches Git and builds resources using the [product's translation rules](../applications/flux/translate.yaml). Neither an application edit nor a dashboard push needs a local render step.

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

| Resource | Consumer | Rendered output |
|---|---|---|
| Cluster | Bootstrap and Flux | A public ConfigMap with the three target versions |
| Machine and RetiredMachine | Bootstrap | Excluded from the applied manifests |
| Keyring | Local operator | Excluded from the applied manifests |
| Application | Flux | Namespaced HelmRelease with a fixed source, account and release name |

The [GitRepository](https://fluxcd.io/flux/components/source/gitrepositories/) selects YAML files. Its artifact can contain encrypted Keyring ciphertext. Treat artifact access as private. The mapper strips the Keyring spec and marks its document as local to the build. The password, issuing keys and bootstrap publisher never belong in the repository reader Secret. Only the repository's read key and host pin go there.

The installed Flux Kustomization carries generic JSON and merge patches. Flux synthesizes the build in memory when the source has ordinary YAML. The [HelmRelease](https://fluxcd.io/flux/components/helm/helmreleases/) receives the package, exact version and values. Native chart options stay in the chart. The configured reconciler cannot write Secrets. The release service account can manage Helm storage and selected workloads in the separate application namespace. It currently cannot create cross-namespace RBAC. Treat that namespace as a single trust domain. Protect direct Git write access accordingly.

Application health remains a separate condition from successful application of its HelmRelease. The [dashboard](../applications/dashboard/) observes the referenced Flux objects and commits only reviewed source edits. It can be removed without stopping Flux.

## Verify the translation

Run `go test -count=1 -v ./applications/flux` with the pinned Flux CLI installed. The test exercises `flux build kustomization --dry-run --in-memory-build` on arbitrary filenames and grouped documents, including a keyring marker. It checks which fields survive and verifies that a direct native HelmRelease is rejected. This tests the mapping locally. Live Git artifact filtering, Helm chart retrieval and rollout need their own checks.
