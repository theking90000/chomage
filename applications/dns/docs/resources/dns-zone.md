# DNSZone

Declare a DNSZone for a domain you manage in Cloudflare.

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

This one zone covers `example.org`, `www.example.org` and `api.example.org`. Add a [DNSRecord](dns-record.md) for each address.

Use a [Key](../../../../docs/resources/core/key.md) name beginning with `opaque-` in `spec.key`. Keep the token itself out of the YAML.
