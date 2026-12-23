# DNS

Define your domain once, then add a record for each IP address.

For example, if your website runs on two servers, declare one [DNSZone](resources/dns-zone.md) for `example.org` and two [DNSRecords](resources/dns-record.md) for `www.example.org`.

| Name | Type | Address |
| --- | --- | --- |
| www.example.org | A | 192.0.2.1 |
| www.example.org | A | 192.0.2.2 |

When a server moves, change its address in Git. When you retire it, remove its record.

## Set up DNS

1. Add the [DNS mapping](../examples/registry.yaml) to your Registry.
2. Copy the [two-server example](../examples/dns.yaml) into your instance. Replace the domain and addresses with yours. Run `uuidgen -r` once for `installationID`.
3. Commit and push to `main`, then run `chomage` to approve the changes.

Chomage checks the records together. In version 0.1.0, you publish them through Cloudflare.
