# Edge CRD

[Install Edge](README.md) before declaring this cluster-scoped
resource. Run `chomage add edge` with the Package present to create a group.

```yaml
apiVersion: edge.chomage.dev/v1
kind: Edge
metadata:
  name: internal
spec:
  members:
    - machine: paris
      address: 10.0.0.2
```

Both member lists use the Kubernetes node name in `machine` as a unique key.
Supply `spec.members` (up to 256 entries) and one selector per member.

| Fields | Match |
| --- | --- |
| `address` | Exact IPv4 or IPv6 address on any active interface |
| `subnet` | Address in the given CIDR with host bits cleared |
| `interface` and `family` | Named interface and either `IPv4` or `IPv6` |

The CLI suggests `uplink0` and `IPv4`. YAML requires explicit values.
Private unicast addresses are eligible. Loopback, link-local and multicast
addresses are excluded. Virtual interfaces count, so a broad subnet may
match several addresses. No selection is inferred from provisioning or
WireGuard endpoints.

## Reading status

Each node checks its interfaces every 10 seconds and refreshes its status
after 30 seconds. A successful entry looks like this for generation 1.

```yaml
status:
  members:
    - machine: paris
      interface: wg0
      address: 10.0.0.2
      reason: Resolved
      observedGeneration: 1
      observedAt: "2026-12-29T12:00:00Z"
```

Use an entry only when the machine is still declared, its generation equals
`metadata.generation`, the reason is `Resolved` and the timestamp is less
than 90 seconds old and not in the future. Schedule expiry even without
watch events. An offline node can leave an old entry behind. A live node
withdraws its own entry when removed. A change to any member invalidates
all earlier generations until fresh observations arrive.

`NoMatch`, `Ambiguous` and `InvalidSelector` carry no usable address.
A failed inventory read leaves the last observation to expire.

[API definition](../../../applications/edge/chart/crds/edges.yaml)

## Edge field reference

`edge.chomage.dev/v1` · Cluster scope · `edges`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `members` | object[] | Required · max items `256` |
| `members[].machine` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` |
| `members[].interface` | string | Optional · min length `1` |
| `members[].family` | string | Optional · `IPv4`, `IPv6` |
| `members[].address` | string | Optional · max length `45` |
| `members[].subnet` | string | Optional · max length `49` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `members` | object[] | — |
| `members[].machine` | string | — |
| `members[].interface` | string | — |
| `members[].address` | string | — |
| `members[].reason` | string | `Resolved`, `NoMatch`, `Ambiguous`, `InvalidSelector` |
| `members[].observedAt` | string | format `date-time` |
| `members[].observedGeneration` | integer | format `int64` |
