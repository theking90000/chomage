# Chomage instance

The source of truth is `chomage.yaml` and the typed files in `resources/`. Files in `examples/` are synthetic documentation and have no operational effect.

## Configure an existing cluster

1. Verify the machine and public trust anchors independently. Complete `cluster.trust` in `chomage.yaml` using the shape below. Never use the example values for a real cluster.
2. Create one file per machine under `resources/machines/` following [the example](examples/beacon.yaml). The filename must equal the resource name plus `.yaml`. Record the exact size of the whole system disk in bytes.
3. For application delivery, configure the GitOps destination and a dedicated read-only Flux key. Create one file per service under `resources/services/` following [the example](examples/welcome.yaml). Service placement references the machine name.
4. Run `bootstrap --validate` to check a complete configuration offline. Commit your changes. With the local client profiles available, run `bootstrap --plan` here to inspect proposed changes, then `bootstrap` to reconcile.

```yaml
# Inside cluster
trust:
  talosCA: sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
  kubernetesCA: sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
  systemUID: 9d1c26df-b04f-4e16-adf5-5bcfaf045d1f
```

## GitOps and dashboard access

The default layout keeps source and generated manifests on `main`. Flux applies only the manifests under `deploy/`. That directory is absent from the draft. Bootstrap creates it after validating the first complete configuration. Edit the source files and let bootstrap regenerate the manifests. Publishing the initial commit alone does not grant Flux access or change a cluster.

Keep the read-only Flux key separate from the identity that publishes changes. If you opted into a dashboard writer, register only `dashboard-writer.pub` with write access to this instance repository. Initialization generates and seals the key locally. It never registers keys with the Git host.

## Recovery

If enabled, `recovery/instance.age` contains the credentials sealed so far. The public SOPS rules live in `.sops.yaml`. Preserve the master passphrase or recovery key independently of this checkout. Keep private keys, client profiles and installation files out of Git.

After verifying cluster trust, select the dedicated `TALOSCONFIG` and `KUBECONFIG` profiles outside this checkout. Run `bootstrap recovery seal --include-platform` to add those profiles to the bundle. Check its coverage with `bootstrap recovery check`. Review and commit the encrypted bundle and public policy after every update. From a fresh clone with the master secret available, run `bootstrap recovery restore` to verify recovery before relying on it.
