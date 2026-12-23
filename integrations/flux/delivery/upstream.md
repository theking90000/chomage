# Private upstream definitions

An isolated Application can package the namespaced API of a controller it ships. The user selects one chart in Git. That chart can request installation of the definition. Only an administrator running bootstrap can approve it.

## Package the definition

Put one upstream CRD in a file under `upstream/` at the root of the chart. List the relative paths as a JSON array in `Chart.yaml`. For example, a test chart using the [HTTP fixture](../../../applications/http/chart/crds/httpmessages.yaml) privately would include the following annotation.

```yaml
annotations:
  chomage.dev/upstream-crds: '["upstream/httpmessages.yaml"]'
```

Include the actual file in the published chart. Keep it out of `crds/`, templates and subcharts. Flux installs public definitions from `crds/*.yaml` and the access controller derives declaration grants from that inventory. Its installer also protects Kubernetes API groups. The private path uses neither that installer nor its grants.

Each file must contain one `apiextensions.k8s.io/v1` CRD with a namespaced scope, one served storage version, a structural object schema with a `spec` object, and no conversion webhook or scale subresource. A status subresource is supported. Supply only `metadata.name`. For a subdomain of `k8s.io` or `kubernetes.io`, also preserve the upstream `metadata.annotations["api-approved.kubernetes.io"]` HTTPS approval URL. Verify the review yourself. Bootstrap checks the URL format and never follows it. Built-in APIs, Chomage and Flux groups remain protected.

## Install and verify

1. Commit and push the Registry and Application with `spec.namespace: isolated`, an exact version and the OCI **manifest digest** in `spec.digest`. A tag alone cannot request this authority.
2. Run `chomage --plan`. Bootstrap needs a verified Registry approval and a matching live Application synced by Flux. If either is pending, run `chomage` to reconcile the prerequisites and check again after Flux catches up.
3. Run `chomage` to review the full definition, Application UID, OCI repository and digest, and normalized spec hash. Check the upstream project and compatibility before approval. Bootstrap reads only the pinned Helm config and its verified chart layer, bounded to 4 MiB compressed and 8 MiB uncompressed. The embedded chart name, version and request must match.
4. Check `chomage kubectl get crd httpmessages.http.example.org -o yaml` for the HTTP example. Verify the bootstrap owner, instance and Application UID labels and the source and digest annotations. Bootstrap checks the stored version, accepted names, establishment, any required Kubernetes approval condition and discovery of the expected namespaced API. Rerun `chomage --plan` after establishment to confirm no pending definition changes.

Bootstrap can approve the API while the workload is waiting for it. Application status tracks the Helm release and public definitions. A running Pod or a successful write alone cannot establish that the dependency is ready.

## Authority and recovery

This request installs only the CRD. It grants no access to the installer, Application, editor or instance sync. Leave generated objects out of instance Git. A source controller still needs independently approved access in its own namespace. Scope both its watch and its RBAC to that namespace. Keep it disabled until the API identity, source ownership and authority are independently verified. In integration testing, check that the instance sync identity cannot write to the source namespace and that a same-kind object in `chomage-apps` cannot influence the controller.

One Application UID and one definition can claim an upstream group. Bootstrap checks complete CRD and APIService inventories before and after review. An incomplete list, competing claim, existing foreign API or altered ownership blocks installation even when discovery shows no active API. Only the [matching local registration](https://github.com/kubernetes/kubernetes/blob/master/pkg/controlplane/controller/crdregistration/crdregistration_controller.go) for the owned CRD is allowed. Both lists must fit the current 4 MiB limit per API response.

Every chart digest change needs fresh approval. Bootstrap accepts only description changes and optional properties without defaults on existing closed objects. It refuses to remove fields, change validation, move storage versions, switch repositories or transfer ownership. A conditional patch checks UID and resource version. After a lost reply, inspect the next plan before approving any remaining difference.

Removing the request or Application retains the CRD and its stored resources. Recreating the Application with the same name gives it a new UID and cannot adopt the retained definition. Preserve the cluster state and workload backups. Resolve ownership, incompatible versions or data migration separately before replacing an installation. Never delete a CRD to clear a conflict. On a replacement cluster, restore the trusted checkout and recovery credentials, make the original pinned artifact available and approve installation again. Restore workload data and verify the source inventory before enabling any external writes.
