# FirewallPolicy

A cluster-scoped FirewallPolicy allows traffic from selected nodes or pods
to host ports on selected Talos machines. The [operator](../../distributions.md#inside-kubernetes)
maintains one [FirewallRule](firewall-rule.md) per destination. Use a
FirewallRule directly for a fixed machine and source network.

## Allow a scraper to reach kubelets

This policy grants TCP 10250 on every node to the internal addresses of
nodes labelled `scraper=true`. Schedule the scraper on those nodes.
Only trusted administrators should control policies, rules and the
labels that select these nodes.

```yaml
apiVersion: networking.chomage.dev/v1
kind: FirewallPolicy
metadata:
  name: kubelet-scrape
spec:
  nodeSelector: {}
  protocol: tcp
  ports: [10250]
  sources:
    - nodeSelector:
        matchLabels:
          scraper: "true"
```

**A node grant covers other traffic using the same source IP.** Talos
enables Flannel masquerading by default. A remote kubelet can see the
source node's address even when a pod initiated the request.
The firewall only controls connectivity. The client still needs kubelet
authentication, authorization and certificate verification.

## Select sources and destinations

- `spec.nodeSelector` selects destinations. Use `{}` for all nodes or
  `matchLabels` to require every listed label. Each selector supports up
  to 32 Kubernetes label pairs.
- `protocol` accepts `tcp` or `udp`. Supply 1–256 distinct `ports` from
  1 to 65535. [FirewallRule port restrictions](firewall-rule.md#apply-and-verify) apply.
- `sources` accepts 1–256 entries. Each entry grants access to every
  listed port. Supply either a node selector or a pod selector with an
  explicit namespace. Source selectors require at least one label.

For traffic that preserves pod IPs, replace the example's `sources` list
with the following entry. Trust everyone who can assign matching labels
in the selected namespace.

```yaml
sources:
  - namespace: monitoring
    podSelector:
      matchLabels:
        app: scraper
```

The operator uses individual IPv4 and IPv6 addresses. It excludes
terminating objects, completed or failed pods, and host-network pods.
A pod can receive access before it becomes ready. If an IP is reused,
the new occupant may inherit access until the operator updates Talos.

## Apply and verify

Check which nodes match the selector before publishing.

Check for one rule per destination with `status.ready: true` and
`status.observedGeneration` equal to its generation. Verify connectivity
from the actual workload. Other rules can independently allow access.

## Withdrawal and replacement

An empty source selection or more than 256 distinct source addresses
withdraws the policy's rules. Failed inventory reads leave existing rules
in place. Deleting the policy triggers Kubernetes garbage collection of
its rules. Talos retains applied grants until the operator removes them.

Before retiring a machine, exclude it from the destinations and let
cleanup finish while it is reachable. A recreated Node with the same
name gets a new rule because its UID changed. The previous rule remains
bound to the original hardware until cleanup succeeds. Replacing hardware
under the same Node UID leaves the original rule blocked. See
[machine identity and removal](firewall-rule.md#machine-identity-and-removal).

## FirewallPolicy field reference

`networking.chomage.dev/v1` · Cluster scope · `firewallpolicies`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `nodeSelector` | map | Required · max keys `1` |
| `protocol` | string | Required · `tcp`, `udp` |
| `ports` | integer[] | Required · min items `1` · max items `256` · item minimum `1` · item maximum `65535` |
| `sources` | object[] | Required · min items `1` · max items `256` |
| `sources[].namespace` | string | Optional · max length `63` · pattern `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` |
| `sources[].podSelector` | map | Optional · min keys `1` · max keys `1` |
| `sources[].nodeSelector` | map | Optional · min keys `1` · max keys `1` |
