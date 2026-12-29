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
[Credential](../../resources/credentials.chomage.dev/credential.md) listed in the DNS
Package. The decrypted payload is a YAML map of environment variables.
Quote values as strings. Keep the plaintext out of Git.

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

DNS uses the [ExternalDNS v0.23.0 factory](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/provider/factory/provider.go).
Other provider integrations are experimental. Supply SDK variables and
ExternalDNS options such as `EXTERNAL_DNS_OVH_ENDPOINT` in the same map.
Providers requiring additional files or a webhook need those dependencies
available separately. The chart supplies only the named credentials. Test
in a disposable zone first. The in-memory test provider is disabled.

## Check the zone

Run `kubectl get domain.dns.chomage.dev example.com -o yaml`. Look for
`status.reason: Ready` and a `status.observedGeneration` matching
`metadata.generation`. Check [each binding](dns-binding.md) separately.
A ready zone can still have conflicting bindings.

For `InvalidProvider`, check the ExternalDNS provider name. For
`CredentialUnavailable`, check that the Package allows the Credential
and the operator can decrypt it. For `ZoneUnavailable`, check the zone
name, filters and list permissions. See [troubleshooting](README.md#verify-and-troubleshoot)
for provider read and write failures.

[API definition](../../../applications/dns/chart/crds/domains.yaml)
