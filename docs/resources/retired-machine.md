# RetiredMachine

A RetiredMachine identifies a [Machine](machine.md) you’ve withdrawn from the cluster. Keeping its identity in Git lets Chomage detect its return.

When you run `chomage`, the CLI checks the registered Kubernetes nodes. It stops if it finds the retired name or hardware UUID, or if it cannot verify that both are absent.

## Example

Declare `old-worker` retired after removing it from the cluster. The declaration itself never drains a node, removes an etcd member or erases a disk.

```yaml
apiVersion: chomage.dev/v1
kind: RetiredMachine
metadata:
  name: old-worker
spec:
  uuid: 1e4dcdd2-5c0b-46c1-8d85-deb5f670c475
```

## [Spec](../../applications/chomage/crds/retiredmachines.yaml)

Use the former Machine’s name as `metadata.name`. Both the name and the UUID must be absent from the active inventory.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `uuid` | string | Yes | Former system UUID in lowercase, hyphenated form. Each retired machine must have a distinct UUID. |
