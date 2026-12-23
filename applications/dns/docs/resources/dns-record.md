# DNSRecord

A DNSRecord declares **one value for a DNS name and record type**. The type tells you how to read the value.

For example, when a service asks you to verify your domain, it may give you a TXT record like this one.

```yaml
apiVersion: dns.chomage.dev/v1
kind: DNSRecord
metadata:
  name: verify-domain
spec:
  domain: example.org
  type: TXT
  value: "verification=abc123"
```

`metadata.name` identifies the record in Chomage. `spec.domain` is the name people and services look up in DNS.

## Choose a type and value

| Type | What the value means | Example `spec.value` |
| --- | --- | --- |
| `A` | IPv4 address | `192.0.2.1` |
| `AAAA` | IPv6 address | `"2001:db8::1"` |
| `CNAME` | The name an alias points to | `www.example.org.` |
| `TXT` | Text supplied by you or a service | `"verification=abc123"` |
| `SRV` | Priority, weight, port and server name | `"10 20 5060 sip.example.org."` |

Write `spec.domain` without a trailing dot. When the **value** contains a domain name, include the final dot.

## Give a name several values

If two services ask you to verify `example.org`, create two TXT records with different `metadata.name` values. Give each its own verification text. Both answers belong to the same name. When you remove one record, the other stays in place.

A CNAME can point to only one name. If two declarations disagree about its target, Chomage reports `ClaimConflict` and keeps the last verified answer.

Chomage selects the [DNSZone](dns-zone.md) automatically. To choose one yourself, set `spec.zone` to the zone’s `metadata.name`.
