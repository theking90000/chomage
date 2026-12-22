# RetiredMachine

A RetiredMachine records the name and hardware UUID of a [Machine](machine.md) you’ve withdrawn from the cluster.

When you run `chomage`, the CLI checks both identifiers against the registered Kubernetes nodes. It stops if either is still in use or if it cannot verify that both are absent.

Declare a RetiredMachine after removing the host. The declaration itself never drains a node, removes an etcd member or erases a disk.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: RetiredMachine
metadata:
  name: old-worker
spec:
  uuid: 1e4dcdd2-5c0b-46c1-8d85-deb5f670c475
```

## Spec

Use the former Machine’s name as `metadata.name`. Both the name and the UUID must be absent from the active inventory.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `uuid` | string | Yes | Former system UUID in lowercase, hyphenated form. Each retired machine must have a distinct UUID. |
