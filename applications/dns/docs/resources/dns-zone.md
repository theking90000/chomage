# DNSZone

A DNSZone connects Chomage to an existing hosted zone.

```yaml
apiVersion: dns.chomage.dev/v1
kind: DNSZone
metadata:
  name: example
spec:
  domain: example.org
  provider: cloudflare
  key: opaque-example-dns
```

`spec.provider` identifies the DNS provider. This example uses Cloudflare.

`spec.key` names an encrypted opaque [Key](../../../../docs/resources/core/key.md) containing one JSON object. Its `provider` and `domain` must match the DNSZone. `accountID` and `zoneID` identify the approved provider account and hosted zone. `env` maps ExternalDNS provider environment variable names to string values, including credentials scoped to the zone. For example, Cloudflare uses `CF_API_TOKEN`. Separately approve delivery of the Key to the DNS Application.

If the provider returns several zones for the domain, set `spec.zoneID` to the zone ID exactly as the provider supplies it.

`spec.domain`, `spec.provider` and `spec.zoneID` are immutable. To change one, declare a new DNSZone and move the records to it.

## Zone selection

A [DNSRecord](dns-record.md) matches a zone at its apex or below it. Chomage selects the most specific match. For example, `www.shop.example.org` selects `shop.example.org` over `example.org`. If the selected zone is unavailable, Chomage waits for it instead of writing to the parent zone.

| Record status reason | Action |
| --- | --- |
| `ZoneNotFound` | Declare a matching zone or correct the record’s zone reference. |
| `AmbiguousZone` | Several zones share the most specific match. Set `spec.zone` on the record to the DNSZone’s `metadata.name`. |
| `ZoneChanged` | Automatic selection would move an existing record. Set `spec.zone` explicitly to confirm which zone should serve it. |

## Removal

Move or withdraw the records first. Keep the DNSZone and its credential available until Chomage finishes removing the old records. Deleting the DNSZone leaves the hosted zone with your DNS provider.
