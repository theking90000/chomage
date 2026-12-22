# Inspect the cluster

With `kubectl-1.37` on your `PATH`, run this command from your instance checkout to list the nodes in your cluster.

```sh
chomage kubectl get nodes
```

The CLI connects to a control plane over [WireGuard](../components/wireguard.md) and supplies a temporary kubeconfig with administrator credentials. Your usual Kubernetes context stays unchanged.

## Check an application

After updating [`welcome`](../resources/application.md#example), check whether the operator reports the new release as ready.

```sh
chomage kubectl -n chomage-apps get applications.chomage.dev welcome -o wide
```

If the update hasn’t taken effect, [check the release and its workloads](../operations/diagnose-convergence.md#find-the-first-stale-layer).

The CLI passes your arguments to `kubectl`. Commands that modify resources act directly on the cluster. To change the declared state, edit the resource in Git.
