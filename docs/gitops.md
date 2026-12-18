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
| Machine, Tunnel and RetiredMachine | Bootstrap | Excluded from the applied manifests |
| Keyring | Local operator | Excluded from the applied manifests |
| Application | Flux | Namespaced HelmRelease with a fixed source, account and release name |
| RepositoryApplication | Bootstrap for access, Flux for rollout | Isolated HelmRelease with the approved OCI chart, image and runtime account |

The [GitRepository](https://fluxcd.io/flux/components/source/gitrepositories/#ignore) selects YAML files. Its [path matcher](https://github.com/fluxcd/pkg/blob/sourceignore/v0.22.0/sourceignore/gitignore/pattern.go) checks the parent directories as well as the filename. The [archive builder](https://github.com/fluxcd/pkg/blob/artifact/v0.27.1/artifact/storage/archive.go) continues walking filtered directories, so a separate directory inclusion rule would also reintroduce non-YAML files. Its artifact can contain encrypted Keyring ciphertext. Treat artifact access as private. The mapper strips the Keyring spec and marks its document as local to the build. The password, issuing keys and bootstrap publisher never belong in the repository reader Secret. Only the repository's read key and host pin go there.

The installed Flux Kustomization carries generic JSON and merge patches. Flux synthesizes the build in memory when the source has ordinary YAML. The [HelmRelease](https://fluxcd.io/flux/components/helm/helmreleases/) receives the package, exact version and values. Native chart options stay in the chart. The configured reconciler cannot write Secrets. The release service account can manage Helm storage and selected workloads in the separate application namespace. It currently cannot create cross-namespace RBAC. Treat that namespace as a single trust domain. Protect direct Git write access accordingly.

Application health remains a separate condition from successful application of its HelmRelease. The [dashboard](../applications/dashboard/) observes the referenced Flux objects and commits only reviewed source edits. It can be removed without stopping Flux.

## An application with Git access

Start with the [dashboard example](../applications/dashboard/examples/). Publish the chart and image, then enter their two different digests. The chart digest identifies the OCI manifest, the image digest selects the multiarchitecture image index. The current binding requires read access to the artifacts without adding credentials to the instance YAML.

Run `bootstrap --plan` and review the separate access request before approving it in `bootstrap`. The [platform binding](../integrations/flux/delivery/) creates the dedicated `chomage-repository` namespace and a second Flux Kustomization using the **same Git source and branch**. It pins the [OCI source](https://fluxcd.io/flux/components/source/ocirepositories/) and injects references to immutable Git Secrets. The dashboard can read the two named Flux objects in the sync namespace. Its reader is the Flux Git identity. Only write mode adds the separate dashboard key. Anyone who can reach the dashboard inherits its Git access.

Flux can apply sizing changes after approval. Replacing the chart, image, account or access level requires a reviewed change to the grant. Bootstrap currently stops on a conflicting grant. Removing the document lets Flux prune the release. The provider key, role grants and immutable Secrets have separate lifetimes. Verify the release has stopped and revoke any obsolete writer at the Git host. Review retained credentials before reusing the namespace. The reader is shared with the main Flux source.

## Verify the translation

Run `go test -count=1 -v ./applications/flux` with the pinned Flux CLI installed. The test exercises `flux build kustomization --dry-run --in-memory-build` on arbitrary filenames and grouped documents, including a keyring marker. It checks which fields survive and verifies that a direct native HelmRelease is rejected. This tests the mapping locally. A separate test builds an actual local Flux source archive and inspects its contents. Live Git fetch, Helm chart retrieval and rollout need their own checks.
