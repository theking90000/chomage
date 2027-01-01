# FirewallRule

A FirewallRule allows inbound traffic to host ports on one Talos machine.
Use [FirewallPolicy](firewall-policy.md) to follow node or pod labels.
For example, this rule exposes HTTP and HTTPS on **all IPv4 addresses** of
`freak1` to any IPv4 source. Use narrower source networks for private services.

```yaml
apiVersion: networking.chomage.dev/v1
kind: FirewallRule
metadata:
  name: ingress-office
spec:
  machine: freak1
  protocol: tcp
  ports: [80, 443]
  sources:
    - 0.0.0.0/0
```

## Apply and verify

Save the example as `firewall.yaml` and replace `freak1` with your Node name.
Commit the file to the repository watched by Flux.

FirewallRule is cluster-scoped. The [operator](../packages.chomage.dev/package.md)
needs Talos API access and a machine with the default ingress action set
to `block`. Restrict write access to trusted administrators.

- `machine` must match the Kubernetes Node name and Talos hostname. Delete and recreate the rule to change machines.
- `protocol` accepts `tcp` or `udp`. List individual ports from 1 to 65535. Enrollment reserves TCP 2379, 2380, 6443, 50000 and 50001 and UDP 4789.
- TCP 10250 reaches the kubelet. Every source in a rule that includes this port must be a single IPv4 (/32) or IPv6 (/128) address. Anyone who can write rules can grant this access.
- `sources` accepts IPv4 and IPv6 network prefixes. Each source can reach every listed port. Other rules can independently allow the same traffic.

When
`status.observedGeneration` matches `metadata.generation`, `ready: true`
means the operator read back the requested Talos configuration. Check the
listener and any upstream firewalls separately.

## Machine identity and removal

Before the first write, the operator records the Talos hardware UUID in
`status.hardwareUUID`. If another machine takes the same name and IP, the
operator blocks changes and keeps the finalizer. A rule with a finalizer
and no recorded UUID also stays blocked.

Delete the rule while the original machine is reachable. The operator waits for
Talos to confirm removal of its rule before completing deletion.

## FirewallRule field reference

`networking.chomage.dev/v1` · Cluster scope · `firewallrules`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `machine` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$` |
| `protocol` | string | Required · `tcp`, `udp` |
| `ports` | integer[] | Required · min items `1` · max items `256` · item minimum `1` · item maximum `65535` |
| `sources` | string[] | Required · min items `1` · max items `256` · item maxLength `49` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `hardwareUUID` | string | — |
| `observedGeneration` | integer | format `int64` |
| `ready` | boolean | — |
| `message` | string | — |
