# Chomage instance

The cluster configuration lives in `chomage.yaml`, with one machine per file in `resources/machines/`. GitOps instances declare applications in `deploy/`. The synthetic files in `examples/` have no operational effect.

## Prepare a fresh Debian machine

With recovery enabled, `bootstrap init` printed the public SSH key for this instance. Install that line for the initial root account using the provider's SSH key field, cloud-init or `authorized_keys`. Use [the public machine key](recovery/machine.pub) directly from Git. Its private half is encrypted in `recovery/instance.age`. Record the server's own Ed25519 host public key separately through a trusted console. Never copy a personal private key into the checkout.

## Configure an existing cluster

1. Verify the machine and public trust anchors independently. Complete `cluster.trust` in `chomage.yaml` using the shape below. Never use the example values for a real cluster.
2. Create one file per machine under `resources/machines/` following [the example](examples/beacon.yaml). The filename must equal the resource name plus `.yaml`. Record the exact size of the whole system disk in bytes.
3. For application delivery, verify the GitOps destination and configure a dedicated read-only Flux key.
4. Run `bootstrap --validate` to check a complete configuration offline. Commit your changes. With the local client profiles available, run `bootstrap --plan` here to inspect proposed changes, then `bootstrap` to reconcile.

```yaml
# Inside cluster
trust:
  talosCA: sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
  kubernetesCA: sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
  systemUID: 9d1c26df-b04f-4e16-adf5-5bcfaf045d1f
```

## Applications on main

With a Git remote, the starter `deploy/kustomization.yaml` includes only `inventory.yaml`. The first sync creates the `chomage-inventory` ConfigMap with an empty `data.services` value. Flux supplies the target namespace. Publishing the initial commit alone does not grant Flux access or change a cluster.

Add native Kubernetes resources, Kustomize directories or Flux `HelmRelease` manifests under `deploy/`. Include each path explicitly in the `resources` list of `deploy/kustomization.yaml`. Keep the inventory entry. Run `kubectl kustomize deploy` to review the manifests locally. Commit the declarations to `main`. Flux reconciles that directory independently of the dashboard.

### Optional service inputs

For a workload prepared to use Kustomize replacements, copy [the local input example](examples/welcome.yaml) to `resources/services/welcome.yaml` and adjust its machine reference. Create `resources/services/kustomization.yaml` with the following content.

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
commonAnnotations:
  config.kubernetes.io/local-config: "true"
resources:
  - welcome.yaml
```

In `deploy/kustomization.yaml`, list `../resources/services` alongside the inventory and the prepared workload. Use `replacements` there to copy fields such as `spec.message` into that workload. The annotation keeps the `chomage.dev/v1` input out of the cluster. Adding an input alone creates no workload. Verify the rendered objects with `kubectl kustomize deploy` before committing.

## Dashboard access

Add `recovery/flux.pub` with read access and `recovery/git-writer.pub` with write access to this repository. Protected Git instances normally have a dedicated `git-writer` key sealed in the archive. If you opted into a dashboard writer, register `recovery/dashboard-writer.pub` with write access to this instance repository. Initialization generates and seals the key locally. It never registers keys with the Git host.

## Recovery

If enabled, `recovery/instance.age` contains the credentials sealed so far. The public SOPS rules live in `.sops.yaml`. Preserve the master passphrase or recovery key independently of this checkout. Keep private keys, client profiles and installation files out of Git.

After verifying cluster trust, select the dedicated `TALOSCONFIG` and `KUBECONFIG` profiles outside this checkout. Run `bootstrap recovery seal --include-platform` to add those profiles to the bundle. Check its coverage with `bootstrap recovery check`. Review and commit the encrypted bundle and public policy after every update. From a fresh clone with the master secret available, run `bootstrap recovery restore` to verify recovery before relying on it.
