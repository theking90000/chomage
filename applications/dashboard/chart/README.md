# Chomage dashboard chart

This chart runs one dashboard pod. The image contains the backend at `/usr/local/bin/dashboard` and the frontend at `/opt/chomage/web`. The process binds to `127.0.0.1:8080` inside the pod. All three probes execute `/usr/local/bin/dashboard health` inside the container.

The chart creates a dedicated ServiceAccount, a Deployment and an ingress-denying NetworkPolicy. It creates no Service, Ingress, persistent volume or Secret. The `Recreate` strategy avoids overlapping dashboard instances during a rollout and causes a short interruption. The Git checkout under `/tmp` is disposable.

## Required values

Supply the following fields in a public values file. The defaults intentionally leave them empty so an incomplete installation fails during rendering.

| Value | Meaning |
| --- | --- |
| `image.repository` | Registry and image path without a tag or digest |
| `image.digest` | Pinned image manifest digest in `sha256:<64 lowercase hex characters>` form |
| `git.repository` | Instance URL in `ssh://git@host/owner/repository.git` form |
| `git.existingSecret` | Name of a pre-existing Secret in the release namespace |

Use a dedicated repository key and independently verified SSH host entries. Provision the Secret outside the public chart inputs. Its keys must be `identity` and `known_hosts`. Only these files are projected under `/var/run/chomage/git`, read-only with mode `0440`. The process runs as UID and GID 65532 with the same filesystem group.

For a private image registry, supply a list of existing pull Secret names in `image.pullSecrets`. The chart source in Flux has its own registry authentication.

## Optional access

- `git.allowEdits` defaults to false. Enable it only with a repository-specific writer key. A push to a watched path can trigger workload reconciliation.
- `telemetry.enabled` defaults to false. In this mode the pod has no mounted Kubernetes API token or runtime RoleBindings from the chart.
- To enable observations, set `telemetry.enabled` to true and supply `telemetry.syncNamespace` and `telemetry.workloadNamespace`. The sync Role permits only `get` on the GitRepository and Kustomization named by `telemetry.fluxName` (default `chomage`). The workload Role permits `get` and `list` on Deployments, DaemonSets and StatefulSets. Add `telemetry.includeHelmReleases: true` only when HelmRelease observations are needed.
- If the Helm installer cannot manage the two target namespaces, set `telemetry.createRBAC` to false and provision the corresponding reader Roles and RoleBindings separately. Bind them to the ServiceAccount named after the release in the release namespace.

The runtime has no Kubernetes write permissions from this chart. The NetworkPolicy leaves egress unchanged. Existing egress restrictions must allow DNS and SSH to the instance host, plus the Kubernetes API when observations are enabled.

## Validate and access

From `applications/dashboard`, run these local checks against your values.

```sh
helm lint chart --strict --values examples/values.yaml
helm template chomage-dashboard chart --namespace chomage-dashboard --values examples/values.yaml
kubectl-1.37 kustomize examples
```

The schema rejects unsupported keys, missing image pins, incorrectly typed booleans and malformed paths. CPU quantities use `m`. Memory, ephemeral storage and `scratchSize` use `Mi`. Requests must fit the limits. The scratch volume must fit the ephemeral storage limit, leaving room for container logs.

After deployment, use a Kubernetes identity authorized for pod port forwarding. Keep access to this tunnel restricted, especially in edit mode.

```sh
kubectl -n chomage-dashboard port-forward --address 127.0.0.1 deployment/chomage-dashboard 8080:8080
```

Open [the local dashboard](http://127.0.0.1:8080/). Stop the tunnel when finished.
