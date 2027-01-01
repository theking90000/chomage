# Domain CRD

After [installing DNS](README.md), run `chomage add dns`
and choose `domain`. The resource name is the DNS zone itself. Create the
zone at the provider first.

```yaml
apiVersion: dns.chomage.dev/v1
kind: Domain
metadata:
  name: example.com
spec:
  provider: cloudflare
  credentials: example-dns
```

Domain is cluster-scoped. Use the existing zone name as `metadata.name`,
in lowercase without the final dot. Both `spec.provider` and
`spec.credentials` are required. The CLI suggests `cloudflare`. YAML has
no provider default. Use the ExternalDNS provider name and a
[Credential](../../resources/credentials.chomage.dev/credential.md) shared
with the cluster operator. Multiple Domains can reference the same Credential.

## Provider credentials

At the Credential prompt, type an existing name to reuse it. To create
one, press Enter, name it, confirm sharing with the cluster operator and
unlock your identity. The wizard encrypts the payload for both recipients
and stages the Credential with the Domain for review.

For Cloudflare, paste the token directly or press Enter for environment
variables. Paste one `KEY=value` or `KEY: value` per line and finish with
a blank line. For AWS and OVH you can press Enter before pasting to get
individual prompts. Terminal input for secrets is hidden.

The examples below show the decrypted payload format. Keep plaintext
out of Git. If you use `chomage credential add` separately, encrypt a
private YAML file containing a map of string values.

### Cloudflare (`cloudflare`)

```yaml
CF_API_TOKEN: "<token>"
```

### OVH (`ovh`)

```yaml
OVH_ENDPOINT: ovh-eu
OVH_APPLICATION_KEY: "<key>"
OVH_APPLICATION_SECRET: "<secret>"
OVH_CONSUMER_KEY: "<consumer key>"
```

### Route 53 (`aws`)

```yaml
AWS_ACCESS_KEY_ID: "<key>"
AWS_SECRET_ACCESS_KEY: "<secret>"
AWS_REGION: us-east-1
```

Include `AWS_SESSION_TOKEN` for temporary credentials. If two hosted zones
share a name, select one with `EXTERNAL_DNS_ZONE_ID_FILTER`. DNS requires a
single matching zone for Route 53 and Cloudflare and checks OVH zone access.

### Other providers

Provider names follow ExternalDNS v0.23.0.
Other provider integrations are experimental. Supply SDK variables and
ExternalDNS options such as `EXTERNAL_DNS_OVH_ENDPOINT` in the same map.
Providers requiring additional files or a webhook need those dependencies
available separately. Test in a disposable zone first. The in-memory test provider is disabled.

## Check the zone

Look for
`status.reason: Ready` and a `status.observedGeneration` matching
`metadata.generation`. Check [each binding](dns-binding.md) separately.
A ready zone can still have conflicting bindings.

For `InvalidProvider`, check the ExternalDNS provider name. For
`CredentialUnavailable`, check the Credential name and confirm that
the operator can decrypt it. For `ZoneUnavailable`, check the zone
name, filters and list permissions. See [access and rotation](README.md#access-and-rotation)
for provider read and write failures.

[API definition](../../../applications/dns/chart/crds/domains.yaml)

## Domain field reference

`dns.chomage.dev/v1` · Cluster scope · `domains`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `provider` | string | Required · min length `1` |
| `credentials` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `reason` | string | — |
| `observedGeneration` | integer | format `int64` |
