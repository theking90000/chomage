# SSO with Pocket ID

Install one SSO package per cluster. Pocket ID hosts passkeys, accounts,
sessions and the admin UI. Chomage translates application requests and
administrator grants into Kubernetes resources. The community
[Pocket ID Operator](https://github.com/aclerici38/pocket-id-operator/tree/v1.4.0)
handles the provider API, administrator login link and client Secrets.
Chomage owns the Edge HTTPRoute and waits for Pocket ID to confirm the
configured administrator. The Chomage controller has no Secret permissions
or Pocket ID API key.

See [Install SSO and grant application access](../../docs/applications/sso/README.md) for the operator guide, Package settings and resource references.

## Maintenance and verification

The [v1.4.0 release](https://github.com/aclerici38/pocket-id-operator/releases/tag/v1.4.0)
provides crds.yaml and install.yaml. Verify release SHA-256 digests,
then copy crds.yaml as chart/crds/pocket-id-v1.4.0.yaml. The bundled
operator manifest consists of the Namespace and all documents starting
at ServiceAccount from install.yaml (original SHA-256
`6a28cb73943aa2b13dbf32ed351c6120134e23fd38539725b0d034faceff4f0e`).
Preserve the upstream license. Update the checksums and both controller
and server image digests together. Helm installs upstream CRDs before
the instance. Review and apply upstream schema changes separately on
upgrades since Helm skips existing files under crds/.

```sh
go test -short ./applications/sso ./cmd/chomage
helm lint applications/sso/chart --strict
helm template sso applications/sso/chart --include-crds -n chomage-system \
  --set image=sso:test,storageClassName=local,credentialsRef.name=sealed-key,ingress.domain=sso.example.com,admin.username=operator,admin.email=ops@example.com
```

On a disposable cluster register two clients with distinct permissions.
Verify login denial without grants, grant both, and confirm each client
receives only its own array. Add a manual group with an overlapping
permission and check that a new login yields the union without duplicates.
Remove the last grant and confirm a fresh login is denied. Test restore
with the original volume and Credential before relying on backups.
