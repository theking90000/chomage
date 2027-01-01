# Certificate CRD

After [installing Certs](README.md), commit this YAML in your infrastructure
checkout. Use an existing namespace and a dedicated Secret name.

```yaml
apiVersion: certs.chomage.dev/v1
kind: Certificate
metadata:
  name: website
  namespace: production
spec:
  secretName: website-tls
  dnsNames:
    - example.com
    - "*.example.com"
    - example.org
```

Both fields are required. Supply 1 to 100 distinct lowercase DNS names,
without a trailing dot. A wildcard is allowed only as the first label.
Leave room for the `_acme-challenge.` prefix within 253 characters.
One Certificate can cover names in multiple DNS zones. DNS selects the
zone and provider for each challenge independently.

The controller maintains a cert-manager Certificate of the same name
in the same namespace. cert-manager writes `tls.crt` and `tls.key` into
the Secret and renews the certificate. Certs restores automatic renewal
if it is disabled on the owned cert-manager Certificate.

Use a unique declaration name within your Git checkout because the Git
editor identifies resources by API version, kind and name.

## Verify

Look for `status.reason: Ready`, a current `status.observedGeneration`
and the expiry in `status.notAfter`. Certs omits the expiry until cert-manager
reports a Ready condition for the current generation of its Certificate.
During issuance, check `issuerReason` and cert-manager events.

- For pending DNS validation, check the [DNSBindings](../dns/dns-binding.md)
  for each challenge name.
- For `NameConflict`, choose another Certificate name.
- For `SecretConflict`, check both Chomage and cert-manager Certificates
  in the namespace. Give each request a dedicated Secret name. The same
  Secret name can be used in different namespaces. To swap two names, move
  one request to a temporary Secret first and wait for each change to apply.
- For `ReconcileFailed`, check controller permissions and cert-manager
  admission errors.

Invalid changes leave the last accepted cert-manager Certificate in place.
To stop renewal, delete the Chomage Certificate. Kubernetes garbage collects
its owned cert-manager Certificate. Secret retention follows cert-manager's
owner reference configuration.

[API definition](../../../applications/certs/chart/templates/certificates.yaml)

## Certificate field reference

`certs.chomage.dev/v1` · Namespaced scope · `certificates`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `secretName` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` |
| `dnsNames` | string[] | Required · min items `1` · max items `100` · item maxLength `239` · item pattern `^(\*\.)?[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?(\.[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)*$` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `observedGeneration` | integer | format `int64` |
| `reason` | string | — |
| `issuerReason` | string | — |
| `notAfter` | string | format `date-time` |
