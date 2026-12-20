# RetiredMachine

A RetiredMachine identifies a host withdrawn from the cluster. Its `metadata.name` is the former [Machine](machine.md) name. Both the name and the hardware UUID must be absent from the active inventory.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.uuid` | string | Yes | Former hardware system UUID in lowercase, hyphenated form. It must be unique across active and retired machines. All-zero and all-`f` UUIDs are invalid. |

Bootstrap checks both identifiers against the authenticated Kubernetes node list. A match or incomplete evidence blocks reconciliation. The declaration authorizes no drain, node deletion, etcd voter removal or disk erasure.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: RetiredMachine
metadata:
  name: old-worker
spec:
  uuid: 1e4dcdd2-5c0b-46c1-8d85-deb5f670c475
```
