# Chomage dashboard chart

This chart renders exactly one Deployment and one NetworkPolicy that denies ingress to its pods. The dashboard listens on `127.0.0.1:8080` inside the pod. Use a private Kubernetes port forward to reach it. The `Recreate` strategy briefly interrupts access during rollouts.

## Public application settings

The [RepositoryApplication example](../examples/console.yaml) supplies an image repository without a tag, a pinned `sha256` digest, and CPU and memory settings. Its package, version and OCI manifest digest identify the approved chart. Set `access` to `read` or explicitly request `write`. The instance contains no Kubernetes binding, account name or Git credential references.

## Platform contract

After separate operator consent, [bootstrap](../../../../integrations/flux/delivery/) provisions the dedicated `chomage-repository` namespace, a runtime ServiceAccount **named exactly after the Helm release** and separate installation and reconciliation accounts. The pod uses its projected API token. The chart never creates a ServiceAccount, Role, RoleBinding or Secret.

In the Flux binding namespace, bootstrap grants that runtime account only `get` on the named `kustomizations.kustomize.toolkit.fluxcd.io` and `gitrepositories.source.toolkit.fluxcd.io` using `resourceNames`. Both objects must have the same namespace and name. The dashboard requires no Secret API reads, Kubernetes writes or cluster-wide permissions. Keep permission to install or change this Deployment restricted to trusted release automation. A pod author in this namespace could mount the same credentials.

At reconciliation, the platform supplies the binding and Secret names. These fields are reserved. Keep them out of the public RepositoryApplication.

| Platform value | Meaning |
| --- | --- |
| `image.pullSecrets` | Optional chart input for existing registry Secrets. The bootstrap binding currently leaves it empty. |
| `binding` | One existing Flux Kustomization in `namespace/name` form, such as `chomage-sync/chomage` |
| `git.readerSecret` | Name of an existing repository-specific reader Secret in the release namespace |
| `git.writerSecret` | Optional name of a separate writer Secret in the same namespace. The empty default keeps the dashboard read-only. |

The binding appears on the pod as the `chomage.dev/kustomization` annotation. The Downward API projects it into `/var/run/chomage/binding/kustomization`.

On every operation the dashboard reads the Kustomization, follows its GitRepository source reference and obtains the SSH URL, branch, revision and target namespace from those live objects. It requires a local target namespace and the single branch `main`. Suspended or deleting objects, alternate sources, remote clusters, redirects and conflicting refs prevent access. A missing binding or revoked API access also blocks Git operations. Flux status changes alone preserve a draft's authorization.

## Credentials and rotation

Bootstrap provisions each immutable Git Secret separately. Each projection contains exactly these files.

| File | Contents |
| --- | --- |
| `repository` | Approved canonical URL matching the GitRepository exactly, such as `ssh://git@host/owner/instance.git` or `ssh://git@host:2222/owner/instance`. A single trailing line feed is accepted. |
| `identity` | Dedicated unencrypted Ed25519 SSH key scoped to this repository |
| `known_hosts` | Independently verified Ed25519 entries for the exact hostname, or `[host]:port` for a custom port |

The pod reads the Secret projections at `/var/run/chomage/reader` and, when selected, `/var/run/chomage/writer`. Both are read-only with file mode `0440`. The pod runs as UID and GID 65532 with the same filesystem group. Its disposable bare repository and temporary SSH files live under a bounded `/tmp` volume.

Give the reader only Git read access. Enabling edits requires a different key with the same repository and host pins. The reader handles fetches and revision checks. The writer handles only the reviewed single-file push. A missing or invalid writer projection cannot authorize changes. If a referenced Secret is missing at startup, Kubernetes waits for it before starting the pod.

The backend rechecks the live binding and the mounted credentials before pushing. A replaced Flux object, changed spec or rotated key invalidates the previous review. Revoke a writer at the Git provider first. Removing the application cannot revoke that key. The current installer refuses to overwrite an existing credential or change access in place. The read key also serves the main Flux source. A Git push can trigger Flux reconciliation of watched paths. It never directly applies host changes.

## Optional workload observations

The default binding grants no workload reads. Additional grants require a coordinated change to the platform policy. The delivery checks reject unrecognized bindings. If extending the policy, grant the release ServiceAccount read access in the Kustomization's target namespace. Use a namespaced Role with verb `get` and explicit `resourceNames` for only the relevant Deployments, StatefulSets or DaemonSets in the `apps` API group. For example, an HTTP application named `welcome` needs only `get` on the Deployment named `welcome`. The subject is the ServiceAccount named after the Helm release in the release namespace.

For a native release, optional `get` on the named `helmreleases.helm.toolkit.fluxcd.io` lets the dashboard follow its local `spec.releaseName`. Grant the corresponding controller name as well. The dashboard inspects controllers with the application or release name and does not enumerate the namespace. Workloads with other names require a separate mapping. Unobserved applications remain unknown. Reads have a four-second budget and cover up to 64 declared applications per refresh.

The NetworkPolicy leaves egress unchanged. Existing egress restrictions must allow DNS, SSH to the approved Git host and the Kubernetes API. The image contains the backend at `/usr/local/bin/dashboard` and frontend at `/opt/chomage/web`. All probes execute `/usr/local/bin/dashboard health` inside the container.

## Validate and access

Run the offline checks from `applications/chomage/dashboard`. The suite verifies the example's package and version, checks that rendering without platform references fails, and runs Helm lint, template and package checks using synthetic platform values merged with `spec.values`. It checks read-only and writer-enabled deployments and the exact set of rendered resources.

```sh
python3 chart-tests/check.py
```

The schema rejects unsupported keys, missing image pins, malformed references and identical reader and writer Secret names. CPU quantities use `m`. Memory, ephemeral storage and `scratchSize` use `Mi`. Requests must fit the limits. Leave enough ephemeral storage above the scratch volume for container logs.

Restrict pod port forwarding to trusted operators. Anyone who can reach the forwarded port can use the dashboard's active Git permissions. After deployment, set `release_namespace` to the isolated namespace where the platform installed `console` and open a local tunnel.

```sh
release_namespace=chomage-repository
kubectl -n "$release_namespace" port-forward --address 127.0.0.1 deployment/console 8080:8080
```

Open [the local dashboard](http://127.0.0.1:8080/) and stop the tunnel when finished.
