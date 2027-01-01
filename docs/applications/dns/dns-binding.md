# DNSBinding CRD

After [installing DNS](README.md), run `chomage add dns` and choose
`binding`. Give each cluster-scoped binding a unique identifier.
Multiple bindings can contribute to the same hostname.

```yaml
apiVersion: dns.chomage.dev/v1
kind: DNSBinding
metadata:
  name: website
spec:
  name: www.example.com
  edge: internet
---
apiVersion: dns.chomage.dev/v1
kind: DNSBinding
metadata:
  name: verification
spec:
  name: example.com
  record:
    type: TXT
    value: "verification=abc"
```

- `spec.name` is required. Supply a full DNS name of up to 253 characters
  with labels of up to 63 characters. DNS ignores case and a final dot.
  The longest matching declared
  [Domain](domain.md) wins. For example, `api.apps.example.com` selects
  `apps.example.com` before `example.com`. This also works for zone roots,
  wildcards and `_acme-challenge` names.
- Supply exactly one of `spec.edge` and `spec.record`. The CLI suggests `edge`.
- `edge` references an [Edge](../edge/edge.md). Fresh observations
  publish A and AAAA values, including private addresses. Check the Edge
  before publishing to a public zone. Stale observations retain existing
  contributions without creating records. Explicitly removing a member
  withdraws its owned address unless another binding needs it. When switching
  from a raw record to an Edge, DNS retains the existing value until a
  member supplies a fresh address.
- A raw record requires `spec.record.type` and a nonempty string in
  `spec.record.value`. Use A, AAAA, TXT, CNAME, MX,
  NS or SRV where supported. Supply TXT as plain text. For MX use
  `"10 mail.example.com."`. MX is enabled for Cloudflare, Route 53, Google, Azure and PowerDNS.
  The OVH driver cannot read MX records. Use a fully qualified SRV target
  ending in a dot.
- Optional `ttl` (1 to 2147483647 seconds) defaults to the existing TTL or the provider's
  default on creation. Incompatible values report `TTLConflict`. OVH cannot
  change the TTL of a retained target. If you see `UnsupportedTTLChange`,
  change the TTL at OVH or omit `ttl` to keep the current value.
- DNS can replace an owned CNAME with an A record or vice versa. A conflicting
  value that must remain at the same name blocks the change with `CNAMEConflict`.

## Ownership

DNS preserves unrelated values when updating a record set. It records
verified contributions in `status.records`. An existing matching value
satisfies a binding without granting ownership. Updates can replace owned
values. Deleting a binding leaves records intact. Changing hostnames,
replacing a Domain or losing status can leave old values for manual cleanup.
A failure between a provider write and a status update can do the same.

Avoid simultaneous writes to the same record set. Some providers replace
the whole set, so a concurrent external change between the read and the
write can be lost. Check provider history if verification fails.

## Check publication

Check that
`status.observedGeneration` matches `metadata.generation` and
`status.reason` is `Published`. Inspect `status.domain` and `status.records`
for the last verified zone and contributions. Use `dig +short www.example.com A`
to check resolver visibility after caches expire.

For `DomainUnavailable`, check the [Domain](domain.md) suffix. For
`EdgeUnavailable` or `PartialEdge`, check the Edge name and the freshness
of each member observation. For `InvalidRecord`, check the value against
its type. For `AmbiguousRecordSet`, inspect provider aliases and routing
policies. DNS leaves those sets alone.

[API definition](../../../applications/dns/chart/crds/dnsbindings.yaml)

## DNSBinding field reference

`dns.chomage.dev/v1` · Cluster scope · `dnsbindings`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `name` | string | Required · max length `253` · pattern `^(\*\.)?([a-zA-Z0-9_-]{1,63}\.)*[a-zA-Z0-9_-]{1,63}\.?$` |
| `ttl` | integer | Optional · min `1` · max `2147483647` |
| `edge` | string | Optional · max length `253` · pattern `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$` |
| `record` | object | Optional |
| `record.type` | string | Required · `A`, `AAAA`, `TXT`, `CNAME`, `MX`, `SRV`, `NS` |
| `record.value` | string | Required · min length `1` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `reason` | string | — |
| `domain` | string | — |
| `domainUID` | string | — |
| `domainGeneration` | integer | format `int64` |
| `name` | string | — |
| `observedGeneration` | integer | format `int64` |
| `records` | object[] | — |
| `records[].type` | string | — |
| `records[].value` | string | — |
| `records[].machine` | string | — |
| `records[].owned` | boolean | — |
