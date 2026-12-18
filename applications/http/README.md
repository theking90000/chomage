# Private GitOps smoke test

This disposable workload serves the text in [welcome.yaml](example/resources/services/welcome.yaml) at `/message.txt` on a ClusterIP service. Use it in an empty test namespace. It tolerates a single control plane and requests 16 MiB. It stores no user data.

```sh
kubectl kustomize applications/http/example/deploy
```

The [root Kustomization](example/deploy/kustomization.yaml) copies the public message into a mounted ConfigMap. Kustomize discards the annotated local input. No Chomage API is installed. Flux runs the same native transformation on the cluster. Kubelet refreshes the projection asynchronously. Check the actual HTTP body separately from the reconciled Git revision.

After review, merge the example's `deploy/` and `resources/services/` into the instance. Commit and push a text change without running bootstrap. To retire this disposable service, revert its introduction and keep the original inventory. Flux prunes the Deployment, Service and message ConfigMap. Never apply this removal procedure to a workload with persistent state without a data retention plan.
