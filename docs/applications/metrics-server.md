# Metrics Server

Metrics Server provides recent pod and node CPU and memory usage for
`kubectl top` and resource-based autoscaling. Install one instance per
cluster. It keeps recent samples in memory.

## Install

In your cluster repository, run the helper, review the proposed commit
and confirm it. Choose `chomage` for the repository name to match the
example, or reuse an existing Repository such as `official`. Select the
official OCI URL and the `main` chart tag. The helper resolves the tag to
a digest once.

```sh
chomage add metrics-server
chomage doctor
git push
```

The helper commits a [Package](../resources/packages.chomage.dev/package.md)
and creates the Repository if needed. The following declaration needs no
values. For manual installation replace the example digest with the result
of `oras resolve ghcr.io/theking90000/chomage/charts/metrics-server:main`.

```yaml
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: metrics-server
spec:
  repositoryRef:
    name: chomage
  chart: metrics-server
  digest: sha256:1111111111111111111111111111111111111111111111111111111111111111
```

## Verify

Once Flux applies the commit, allow time for the firewall rules and
the first samples. The doctor command checks the Git declaration.
Use these commands to check the running cluster.

```sh
kubectl get packages.packages.chomage.dev metrics-server -o yaml
kubectl -n chomage-metrics-server rollout status deployment/metrics-server
kubectl wait --for=condition=Available apiservice/v1beta1.metrics.k8s.io --timeout=2m
kubectl top nodes
kubectl top pods -A
```

## Defaults and overrides

| Package value under `spec.values` | Default |
| --- | --- |
| `image` | Upstream Metrics Server v0.9.2 pinned by digest |
| `metricResolution` | 15s |

The chart schedules one replica on a control-plane node, tolerates the
control-plane NoSchedule taint and requests 100m CPU and 200Mi memory.
It always installs a FirewallPolicy for kubelet access on TCP 10250.

Use a duration such as `15s`, `30s` or `1m` for `metricResolution`. With
the upstream 10-second kubelet timeout, use at least 12 seconds for
whole-second intervals. For example, to collect samples every 30 seconds
set the following field on the Package.

```yaml
spec:
  values:
    metricResolution: 30s
```

The policy grants access to all nodes from control-plane IPs and
Metrics Server pod IPs. Flannel can masquerade other workloads behind
those same node IPs. Restrict access to the namespace and its labels.

## Troubleshooting and removal

- For pending pods, check node labels, taints and available resources.
- For missing samples, inspect `kubectl -n chomage-metrics-server logs deployment/metrics-server`.
  For TLS errors, check [kubelet serving certificate issuance](../resources/kubernetes.chomage.dev/kubernetes-configuration.md#kubelet-serving-certificates).
  For timeouts, inspect
  [generated rules](../resources/networking.chomage.dev/firewall-policy.md#apply-and-verify).
- For an unavailable APIService, run `kubectl describe apiservice v1beta1.metrics.k8s.io`.
  The chart pins the service certificate in the APIService and reuses the
  TLS Secret across upgrades. Plan rotation before its ten-year expiry.
- Before removal, check autoscalers that use CPU or memory. Remove the
  declaration from Git, sync, then run `kubectl delete packages.packages.chomage.dev metrics-server`
  if it still exists. Keep Flux, the operator and target machines online
  during cleanup. Helm retains the namespace.
