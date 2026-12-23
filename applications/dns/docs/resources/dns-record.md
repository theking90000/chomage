# DNSRecord

A DNSRecord associates a name such as `www.example.org` with one IP address.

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

Use `A` for IPv4 and `AAAA` for IPv6.

For a second address, copy the record and change `metadata.name` and `spec.value`. Keep `spec.domain` the same.

Chomage chooses the most specific matching [DNSZone](dns-zone.md). To choose one yourself, set `spec.zone` to its name.
