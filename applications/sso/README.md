# SSO with Pocket ID

Install one SSO package per cluster. Pocket ID hosts passkeys, accounts,
sessions and the admin UI. Chomage translates application requests and
administrator grants into Kubernetes resources. The community
[Pocket ID Operator](https://github.com/aclerici38/pocket-id-operator/tree/v1.4.0)
handles the provider API, HTTPRoute and client Secrets. The Chomage
controller has no Secret permissions or Pocket ID API key.

## Install

1. Prepare a StorageClass with ReadWriteOnce support, an Edge, Ingress,
   DNS and Certs. Use a dedicated, stable HTTPS hostname. Passkeys depend
   on the hostname. **Restrict access to the first administrator during
   setup** using a private Edge or firewall. On an empty database, the
   first visitor who completes setup becomes administrator. Do this
   before creating any SSOUser, which would close initial setup.
2. Run `chomage add sso` in the infrastructure checkout. Choose the chart
   repository and tag, Edge, hostname, StorageClass, optional PVC name
   and a dedicated encryption Credential. The wizard resolves the chart
   digest. It can generate a new random key and encrypt it for the
   operator and personal identity when the Credential is missing.
   Reuse the original Credential when restoring. Run `chomage doctor`
   to check the package values and Credential reference.
3. Review the changes and let the cluster reconcile. Visit
   `https://sso.example.com/signup/setup` on your own domain, create the
   first administrator and enroll a backup passkey. Verify access before
   opening the Edge to other users. Keep this account outside SSOUser.
4. Add application and group resources below. Use the UI for the remaining
   accounts and their memberships. As with GitWatch, the Edge parent
   delegates DNS and automatic HTTPS to Chomage Ingress.

Example `Package/sso` **spec.values** (the CLI supplies the repository and digest):

```yaml
storageClassName: local
pvcName: pocket-id-data
storageSize: 1Gi
credentialsRef:
  name: pocket-id-encryption
ingress:
  enabled: true
  edge: private
  domain: sso.example.com
sessionDuration: 43200
```

- `storageClassName` is always required. `pvcName` overrides the name of
  the chart-managed SQLite claim, default `pocket-id-data`. The chart
  retains this claim on uninstall. Changing its name selects a different
  database. Plan storage migrations separately.
- `credentialsRef.name` is required. The Chomage Secrets reconciler fills
  key `key` in Secret `pocket-id-encryption` via `credentials.chomage.dev/key`.
  Use a high-entropy operator-shared Credential. Never put its plaintext
  in values. Restore the same key with the data volume. Changing the
  reference alone cannot re-encrypt the database.
- `ingress.domain` is required. `ingress.edge` defaults to `internet`.
  The operator generates a root HTTPRoute to Service pocket-id on port
  1411. Disable with `ingress.enabled: false` if managing routing separately.
- `sessionDuration` is the Pocket ID browser session duration in minutes
  (default 30 days). Client token and application session lifetimes differ.
- The package installs in `chomage-system`. Only groups and users there
  are reconciled. Clients and labeled ConfigMaps are watched in every
  namespace. A manual Helm installation uses the release namespace for
  administration. Supply the Chomage controller image when testing a
  source checkout. The published chart includes it.

## Register an application

For a hard installation dependency, apply this namespaced resource once
the SSO CRDs exist. The application chooses its callbacks, permission
vocabulary and local Secret name.

```yaml
apiVersion: sso.chomage.dev/v1
kind: OIDCClient
metadata: {name: reports, namespace: apps}
spec:
  displayName: Reports
  redirectUris: ["https://reports.example.com/callback"]
  permissions:
    - {name: read, description: View reports}
    - {name: write, description: Edit reports}
  secretName: reports-oidc
```

For independent installation, publish the equivalent ConfigMap instead.
It can predate SSO. Removing its label or invalidating its payload withdraws
the generated client. Kubernetes owner references handle source deletion.
A same-named direct client takes precedence and is never adopted.

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: reports
  namespace: apps
  labels:
    sso.chomage.dev/client: "true"
data:
  client.yaml: |
    version: v1
    displayName: Reports
    redirectUris: ["https://reports.example.com/callback"]
    permissions: [{name: read}, {name: write}]
    secretName: reports-oidc
```

Use exact HTTPS redirect URLs. The operator writes a confidential client
Secret in the application's namespace with `client_id`, `client_secret`,
`issuer_url`, `discovery_url`, `authorization_url`, `token_url` and
[other keys](https://github.com/aclerici38/pocket-id-operator/blob/v1.4.0/docs/guides/pocketidoidcclient.md#credentials-secret).
Give each client a dedicated Secret. Use a required Secret volume to
block startup or an optional volume with application reload support for
late activation. Environment variables need a restart on change. A CRD
alone gives no guarantee of a live provider.

## Grant access

```yaml
apiVersion: sso.chomage.dev/v1
kind: SSOUser
metadata: {name: alice, namespace: chomage-system}
spec:
  username: alice
  email: alice@example.com
  firstName: Alice
  lastName: Example
---
apiVersion: sso.chomage.dev/v1
kind: SSOGroup
metadata: {name: editors, namespace: chomage-system}
spec:
  displayName: Editors
  members:
    - username: alice
  grants:
    - clientRef: {namespace: apps, name: reports}
      permissions: [read, write]
```

Omit `members` to manage the group in the Pocket ID UI. An explicit
list replaces all memberships, including manual edits. `members: []`
empties the group. Separate manual and Git-managed groups can carry
the same grants. Usernames must exist. SSOUser manages ordinary accounts
only. Pocket ID may adopt an account by username or email and overwrite
its profile and admin flag. Review matches first. Use the Pocket ID UI
to issue initial sign-in links for new users. Removing SSOUser retains
the provider account by default. Removing a managed group deletes it.

A grant identifies one client by namespace and name. Grants survive
application absence and apply again if that identity is reused. Remove
obsolete grants before reassigning a namespace or client. Unknown
permissions and missing clients report UnresolvedGrant. Other valid
permissions still apply. A client with no authorized groups receives
an explicit empty allowlist. Only reconciled groups can enable access.

Pocket ID combines the permission arrays for all of a user's groups.
The client-specific policy emits `permissions` in the ID token and
UserInfo for the openid scope. Request profile and email as needed.
For Alice the application receives `{"permissions":["read","write"]}`.
Validate issuer, audience, signature and expiry with an OIDC library.
Enforce grants in the application, denying missing permissions. Removing
a grant affects subsequent authorization. Already issued tokens and
application sessions can remain valid until expiry or explicit revocation.

## Trust boundaries and operations

This setup assumes a single trusted administrative domain. Restrict
writes to the administrative namespace, upstream CRDs, generated
resources and application requests. Treat permission to edit labeled
ConfigMaps as permission to register callbacks and receive credentials
for that application. The bundled upstream controller has cluster-wide
Secret and workload privileges. Reserve the `chomage_` custom claim
prefix for this controller. Per-user values override inherited claims.
Audit unmanaged clients and their policies because the built-in profile
mapping can release all custom claims.

```sh
kubectl get oidcclients.sso.chomage.dev -A
kubectl -n chomage-system get ssogroups,ssousers,pocketidinstances,httproutes,pvc
kubectl -n apps get pocketidoidcclients,pocketidclaimmappingpolicies
kubectl -n apps describe oidcclient.sso.chomage.dev reports
kubectl -n apps get secret reports-oidc
```

Ready reflects the upstream Ready condition for its current generation.
Check the corresponding upstream resource for detailed errors. A
missing enrollment, unknown username, Secret conflict or absent
provider can delay convergence. The controller rechecks every minute
and wakes on resource changes.

Back up SQLite with a consistent snapshot and preserve the encrypted
Credential and recovery identities independently. For removal, withdraw
requests and groups while the operator can still process finalizers,
then uninstall the package. The PVC and CRDs are retained. Restore to a
restricted Edge before making the same issuer public again.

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
  --set image=sso:test,storageClassName=local,credentialsRef.name=sealed-key,ingress.domain=sso.example.com
```

On a disposable cluster register two clients with distinct permissions.
Verify login denial without grants, grant both, and confirm each client
receives only its own array. Add a manual group with an overlapping
permission and check that a new login yields the union without duplicates.
Remove the last grant and confirm a fresh login is denied. Test restore
with the original volume and Credential before relying on backups.
