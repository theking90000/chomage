# DNSZone

A DNSZone connects Chomage to an existing zone at your DNS provider. Declare it once, then add [DNSRecords](dns-record.md) for the domain and its subdomains.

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

Here, `example` is the name you use in Chomage, `example.org` is the domain, and `cloudflare` hosts the zone. Set `key` to the name of the encrypted [Key](../../../../docs/resources/core/key.md) that holds the provider credential. If the provider has several zones for the same domain, use `zoneID` to identify the right one.

## Which zone gets a record?

Chomage chooses the most specific match. If you declare both `example.org` and `eu.example.org`, a new record for `www.eu.example.org` goes in `eu.example.org`.

If two zones match equally well, set `spec.zone` on the record. For this example, use `zone: example` to choose the parent zone.

Before removing a DNSZone, move or remove its records. Removing the declaration leaves the hosted zone at your provider intact.
