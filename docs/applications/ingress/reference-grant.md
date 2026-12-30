# ReferenceGrant CRD

To share a TLS Secret across namespaces, grant the [Gateway](gateway.md)
permission to reference it and the [Ingress](README.md) controller
permission to read it. Both permissions belong in the Secret's namespace.

## Share a wildcard certificate

Keep independent Certificates in an application or security namespace.
The example below shares a single Certificate for `app1.example.com` and
`app2.example.com`. Apply the permissions below before creating routes.

```yaml
apiVersion: certs.chomage.dev/v1
kind: Certificate
metadata:
  name: apps
  namespace: security
spec:
  secretName: apps-tls
  dnsNames: ["*.example.com"]
```

Ingress prefers an independently declared exact name, then a wildcard
covering one label. Add `example.com` separately to cover the apex.
Equally preferred matches set `TLSReady=False` with `AmbiguousCertificate`.
A pending or failed match prevents duplicate requests. A previously valid,
authorized certificate can continue serving while the preferred one issues.

Only uncovered names get an automatic Certificate. If the HTTPRoute arrives
first, issuance may already have started. Ingress retires the automatic
request after the Gateway switches and its proxies acknowledge the new
configuration. Removing the shared declaration restores automatic requests
and can interrupt HTTPS during issuance. Each participating node receives
the shared private key, including nodes on different Edges.

## Authorize the Gateway

Create both permissions in `security`. The ReferenceGrant permits the Gateway reference. The Role
and binding allow the controller to read just the named Secret. Install the
permissions and Certificate before the routes to avoid initial issuance.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: ReferenceGrant
metadata: {name: apps, namespace: security}
spec:
  from:
    - {group: gateway.networking.k8s.io, kind: Gateway, namespace: chomage-ingress}
  to:
    - {group: "", kind: Secret, name: apps-tls}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: read-apps-tls, namespace: security}
rules:
  - apiGroups: [""]
    resources: [secrets]
    resourceNames: [apps-tls]
    verbs: [get]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: {name: read-apps-tls, namespace: security}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: Role, name: read-apps-tls}
subjects:
  - {kind: ServiceAccount, name: ingress, namespace: chomage-ingress}
```

## Verify access

```sh
kubectl -n security get referencegrant apps -o yaml
kubectl -n security get certificates.certs.chomage.dev apps -o yaml
kubectl -n chomage-ingress get gateway internet -o yaml
```

Check that the HTTPS listener references `apps-tls` in `security` and
that the [HTTPRoute](http-route.md) reports `TLSReady=True`. Revoking
the grant makes the shared Secret ineligible. Ingress can request an
automatic replacement if the route still requires HTTPS.

[API definition](../../../applications/ingress/chart/crds/gateway.networking.k8s.io_referencegrants.yaml)

## Allow a cross-namespace Service backend

For an HTTPRoute in `apps` to use
`backendRefs: [{name: api, namespace: shared, port: 80}]`, the owner of
`shared` can grant access to that Service.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: ReferenceGrant
metadata:
  name: apps-to-api
  namespace: shared
spec:
  from:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      namespace: apps
  to:
    - group: ""
      kind: Service
      name: api
```

This authorizes every HTTPRoute in `apps` to use the named Service.
Omitting `to[].name` authorizes all Services in `shared`. Same-namespace
references need no grant. Removing the last matching grant sets
`ResolvedRefs=False` with reason `RefNotPermitted` on reconciliation.
The denied backend's share of traffic receives HTTP 500.

Ingress rechecks published cross-namespace Service grants before looking
up Edges, Gateways or routes. When it observes a revocation, it withdraws
the affected backend even if a later API call fails. Unrelated listeners
keep their previous configuration during an outage. New grants and route
status updates require the normal reconciliation pass to succeed.
