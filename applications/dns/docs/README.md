# DNS

Use DNS to point a website to a server, give it another name, or prove you own a domain.

A [DNSZone](resources/dns-zone.md) tells Chomage **where** to publish records. A [DNSRecord](resources/dns-record.md) tells it **what** to publish.

For example, one zone for `example.org` can hold all three records below.

| Name | Type | Value | Purpose |
| --- | --- | --- | --- |
| `www.example.org` | `A` | `192.0.2.1` | Point the website to a server |
| `shop.example.org` | `CNAME` | `www.example.org.` | Give the website another name |
| `example.org` | `TXT` | `verification=abc123` | Prove domain ownership to a service |

If the website moves, change the address on `www.example.org`. The shop follows the same name, and the verification record stays untouched.
