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
Commit the file to the repository watched by Flux or apply it directly.

```sh
kubectl get nodes -o wide
kubectl apply -f firewall.yaml
kubectl get firewallrule ingress-office -o yaml
```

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

Only the operator holding the `chomage-talos` Lease in `chomage-system`
reconciles firewall rules and storage pools. A replacement replica may wait for
the 45-second Lease to expire. Firewall timeouts do not delay Flux reconciliation.

## Machine identity and removal

Before the first write, the operator records the Talos hardware UUID in
`status.hardwareUUID`. If another machine takes the same name and IP, the
operator blocks changes and keeps the finalizer. A rule with a finalizer
and no recorded UUID also stays blocked.

Delete the rule while the original machine is reachable. The operator waits for
Talos to confirm removal of its rule before completing deletion.
