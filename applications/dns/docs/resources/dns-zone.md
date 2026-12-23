# DNSZone

A DNSZone names an existing Cloudflare destination for the [DNS preview](../README.md). It never creates or deletes a hosted zone. Use a lowercase resource name beginning with a letter, up to 63 characters, with digits and internal hyphens allowed.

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

## [Spec](../../chart/crds/dnszones.yaml)

| Field | Contract |
| --- | --- |
| `domain` | Required immutable zone apex. Use a lowercase ASCII domain with at least two labels, no wildcard or trailing dot. |
| `provider` | Required immutable `cloudflare`. |
| `key` | Required name of the intended opaque Key, beginning with `opaque-`. Keep the credential itself out of this resource. |
| `zoneID` | Optional immutable Cloudflare zone ID, 32 lowercase hexadecimal characters. Duplicate IDs block the affected zones. |

The preview does not read the Key, verify a Cloudflare account or check that the zone exists. A reference grants no delivery authority. Do not provision a write token for this release.

For an address below several zones, the [record](dns-record.md) selects the most specific matching apex unless you name a zone explicitly. Remove dependent records and check the remaining proposals before retiring a zone. See [status and recovery](../README.md#check-the-result).
