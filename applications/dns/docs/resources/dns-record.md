# DNSRecord

Each DNSRecord proposes one address. The [DNS preview](../README.md) combines all matching declarations with the same selected [DNSZone](dns-zone.md), owner name and address family. Identical values count as separate contributors to one answer.

```yaml
apiVersion: dns.chomage.dev/v1
kind: DNSRecord
metadata:
  name: first
spec:
  domain: www.example.org
  type: A
  value: 192.0.2.1
```

## [Spec](../../chart/crds/dnsrecords.yaml)

| Field | Contract |
| --- | --- |
| `domain` | Required lowercase ASCII owner name, including the apex when appropriate. Use labels of 1–63 letters, digits or internal hyphens without a trailing dot. Allow room for the ownership prefix within the 253-character limit. |
| `type` | Required immutable `A` or `AAAA`. |
| `value` | Required string containing one IPv4 or IPv6 address of that family. The controller rejects mapped IPv4 and scoped IPv6 addresses. |
| `zone` | Optional DNSZone name. The owner must be at or below its apex. |

Use a lowercase resource name beginning with a letter, up to 63 characters, with digits and internal hyphens allowed. Without an explicit reference, the longest matching zone wins. A tie requires `spec.zone`. No match, a missing explicit zone or a terminating selected zone blocks the proposal.

## Status

Check that `status.observedGeneration` and the Ready condition match the current generation. The `proposal` contains `zone`, `zoneUID`, `zoneGeneration`, `contributors` and the sorted distinct `targets`. The [two-record example](../../examples/dns.yaml) shows how to combine addresses. Editing or removing a contributor changes the proposal only. This release never reports successful publication or provider withdrawal.
