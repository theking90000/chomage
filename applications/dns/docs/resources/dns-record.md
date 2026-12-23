# DNSRecord

Each DNSRecord declares one value for a name and type.

```yaml
apiVersion: dns.chomage.dev/v1
kind: DNSRecord
metadata:
  name: web-one
spec:
  domain: www.example.org
  type: A
  value: 192.0.2.1
```

Write `spec.domain` in lowercase without a trailing dot. Use a trailing dot for absolute domain names in `spec.value`.

| `spec.domain` | `spec.type` | `spec.value` |
| --- | --- | --- |
| `www.example.org` | `A` | `192.0.2.1` |
| `www.example.org` | `AAAA` | `2001:db8::1` |
| `example.org` | `TXT` | `"verification=abc123"` |
| `shop.example.org` | `CNAME` | `stores.example.net.` |
| `_sip._tcp.example.org` | `SRV` | `10 5 5060 sip.example.org.` |

Chomage selects the most specific matching [DNSZone](dns-zone.md). To choose explicitly, set `spec.zone` to the DNSZone’s `metadata.name`, such as `example`.

## Shared answers

Chomage combines values for the same zone, name and type. Declare a second A record named `web-two` with the same domain and `value: 192.0.2.2` to publish both website addresses. Duplicate values appear once and remain until the last declaration requesting them is removed.

For two independent TXT values, create two DNSRecords. Quoted segments in one value, such as `'"part one" "part two"'`, form a single TXT record.

If two declarations request different CNAME targets for the same name, Chomage reports `ClaimConflict` and preserves the last verified answer. Resolve the conflict by correcting or withdrawing a declaration.

## Changes and removal

Edit `spec.value` to replace a value. Change `spec.domain` or `spec.zone` to move it. Chomage verifies the new set at the provider before withdrawing the record’s contribution to the old set. Values still requested by other declarations remain in place. If automatic zone selection changes, confirm the destination with `spec.zone`.

`spec.type` is immutable. To change type, withdraw the old declaration and create a new one. Delete a DNSRecord from Git to withdraw its value.
