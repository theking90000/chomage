# Edge

An [Edge](../resources/edge.chomage.dev/edge.md) names a group of Kubernetes
nodes and tracks one address per member. You can use the same node in
different groups, including LAN and WireGuard networks. Edge observes local
addresses only. It never opens ports, changes the host network, publishes
DNS records or tests reachability.

## Install

1. In your infrastructure checkout, run `chomage add edge`. Select the
   chart repository and tag. Review and push the commit.
2. Wait for `kubectl wait --for=condition=Established crd/edges.edge.chomage.dev`
   and `kubectl -n chomage-edge rollout status daemonset/edge`.
3. Run `chomage add edge` again. Enter the Edge name, the node name shown
   by `kubectl get nodes`, and the selector. Repeat for additional members.
   Check the commit with `git show`, run `chomage doctor` and push.

The first command creates this Package with the resolved chart digest.
The second creates a separate declaration once Kubernetes knows the type.

```yaml
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: edge
spec:
  repositoryRef: {name: official}
  chart: edge
  digest: "sha256:<64 hexadecimal characters>"
```

```yaml
apiVersion: edge.chomage.dev/v1
kind: Edge
metadata:
  name: office
spec:
  members:
    - machine: paris
      interface: uplink0
      family: IPv4
    - machine: berlin
      subnet: 192.168.10.0/24
```

## Verify

Run `kubectl get edge office -o yaml`. Look for a fresh `Resolved`
observation for each declared machine. For `NoMatch`, check the interface
is up and the address is assigned locally. For `Ambiguous`, narrow the
subnet or specify an exact address. For missing or expired observations,
check pod placement, node names, clock synchronization and logs with
`kubectl -n chomage-edge get pods -l app.kubernetes.io/instance=edge -o wide`
and `kubectl -n chomage-edge logs <pod>`.

## Access and removal

Install once in a trusted cluster. The chart creates the dedicated
`chomage-edge` namespace with privileged Pod Security enforcement to allow
host networking. Restrict workload creation there to trusted administrators.
Helm removes this namespace on uninstall, so keep unrelated workloads out.
Each Linux pod can reach host network services and uses its ServiceAccount
to list Edges and patch Edge status. It needs no Talos access or Linux
capabilities. All pods share that authority. Kubernetes field ownership
prevents accidental collisions, but a compromised pod could forge another
member's status. Treat these observations as trusted only within that boundary.

Remove a member in Git to stop using it immediately after sync. Remove Edge
declarations before removing the Package. Helm leaves the CRD installed.
Remove it manually only when all Edge data can be discarded. Apply updated
CRD definitions before chart upgrades that change the schema.
