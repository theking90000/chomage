# OIDCClient CRD

`sso.chomage.dev/v1` · Namespaced · `oidcclients` · [API definition](../../../applications/sso/chart/templates/resources.yaml)

Register one confidential OpenID Connect client in the application's namespace.
[SSO](README.md) must supply the API before you can declare this resource.
Use a Kubernetes DNS subdomain name. Namespace and name together identify
the client across reinstalls. Remove old [group grants](sso-group.md)
before reusing that identity for a different application.

```yaml
apiVersion: sso.chomage.dev/v1
kind: OIDCClient
metadata: {name: reports, namespace: apps}
spec:
  identifier: reports
  displayName: Reports
  redirectUris: ["https://reports.example.com/callback"]
  permissions:
    - {name: read, description: View reports}
    - {name: write, description: Edit reports}
  secretName: reports-oidc
```

## Fields

Replace the example URL with the callback configured in Reports.

| Field | Type | Constraints |
| --- | --- | --- |
| `spec.identifier` | string | Optional cluster-wide name for [logical grants](sso-group.md#choose-the-client). Matches `^[a-z][a-z0-9_-]{0,62}$`. |
| `spec.displayName` | string | Required, 1–50 characters, with visible text. |
| `spec.redirectUris` | string array | Required, at least one absolute HTTPS URL with a host. No credentials, wildcard, fragment, spaces or backslashes. |
| `spec.permissions` | object array | Required, at least one entry. Lists supported permissions. Only group grants assign them. |
| `spec.permissions[].name` | string | Required and unique per client. Matches `^[a-z][a-z0-9_-]{0,62}$`. |
| `spec.permissions[].description` | string | Optional explanation with no authorization effect. |
| `spec.secretName` | string | Required DNS subdomain, at most 253 characters. Reserve a separate Secret name in this namespace. |

The identifier is separate from the OAuth client ID. Changing it redirects
which logical grants apply. It does not change the Secret name or move
the registration. Omitting it allows only explicit `clientRef` grants.
An application name alone never supplies an identifier.

Changing the callback changes where users can return after login.
Restrict writes to people you trust with the application's credentials.
Removing a permission invalidates grants for that permission.

## Register before installing SSO

Use this ConfigMap **instead of** the direct declaration if the application
must install on clusters without SSO. Keep the label, data key and version
as shown. Use exactly one YAML document in `client.yaml`. A second
document, even an empty or malformed one after `---`, invalidates the
request. The remaining fields follow the same rules as `spec`.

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
    identifier: reports
    displayName: Reports
    redirectUris: ["https://reports.example.com/callback"]
    permissions: [{name: read}, {name: write}]
    secretName: reports-oidc
```

SSO discovers labeled ConfigMaps across namespaces, including existing ones.
Edit the ConfigMap to update its same-named OIDCClient. A direct client
with that name keeps ownership. Without SSO, the ConfigMap stays idle.

**Validate the whole payload before publishing.** Removing the label,
deleting the source or publishing an invalid request withdraws the generated
client and can remove its Secret. An unknown field, including one inside
a permission, or a non-string description makes the request invalid.
Correct the ConfigMap to register the client again. The Secret can change,
so reload the application credentials. A temporary API error preserves
the previous registration while Chomage retries.

## Delivery and status

Check [resource status](README.md#read-resource-status). A ready client
also reports `status.clientId` and `status.issuer` (strings) and
`status.secretRef.name` (string in the same namespace). `Ready` can
coexist with zero authorized groups. In that case Pocket ID blocks logins.

If the application policy fails, SSO requests an empty list of allowed
groups and switches the client to a separate policy with no claim mappings.
Reserve `chomage-system/chomage-sso-deny` for this purpose. When the
application policy recovers, the client returns to its configured grants.
During a provider outage the last applied settings may remain active.
Confirm revocation in Pocket ID and with a fresh login before assuming
access has ended.

Read `client_id`, `client_secret` and `issuer_url` from the generated
[Secret](https://github.com/aclerici38/pocket-id-operator/blob/v1.4.0/docs/guides/pocketidoidcclient.md#credentials-secret).
A conflicting unmanaged Secret blocks delivery. A required Secret volume
delays container startup. For optional integration, use an optional volume
and reload the files when they appear or change. Environment variables
require a restart. Keep protected routes closed during outages.

The `openid` scope releases the client's `permissions` array in the ID token
and UserInfo. Request `profile` for name and preferred username and `email`
for email and verification status. Verify issuer, audience, signature and
expiry. Deny missing permissions. Restrict changes to Pocket ID policies
and individual custom claims. Individual values override group claims,
and a wildcard policy on another client can disclose other applications'
permissions.

Deleting the client starts cleanup of its registration, policy and Secret.
Check completion in Pocket ID before reusing a name. Existing tokens,
sessions and copied credentials need separate revocation.
