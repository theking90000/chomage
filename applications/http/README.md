# Private HTTP application

[welcome.yaml](examples/welcome.yaml) declares the [HTTP chart](chart/) from the [`chomage` Registry](../../docs/resources/core/registry.md#example). Copy the [Application](../../docs/resources/core/application.md#example) into your instance, run `chomage --validate` from its root, then commit and push to `main`.

The chart serves the public `spec.values.message` at `/message.txt` on a ClusterIP Service. For a release named `welcome` in the same namespace, the in-cluster address is `http://welcome/message.txt`. A message edit updates the ConfigMap. Kubelet refreshes the mounted file asynchronously, so check the HTTP response separately from the reconciled Git revision.

By default, the single non-root BusyBox pod uses the pinned multi-architecture digest, requests 5 millicores and 16 MiB of memory, and has no API token, persistent storage or external endpoint. Treat every message as readable by other workloads with network access to the Service.

| Value under `spec.values` | Behavior |
| --- | --- |
| `message` | One nonempty line of public text, at most 200 UTF-8 bytes |
| `machine` | Omit for normal scheduling. To select a node, use a Machine resource name that also equals the verified `kubernetes.io/hostname` label. The chart uses that exact value as its selector. |
| `serveMessages` | Set to `true` to serve [HTTPMessages](#serving-httpmessages) in addition to the chart’s own message. Defaults to `false`. |
| `tolerateControlPlane` | Defaults to `false`. Set to `true` to tolerate the `node-role.kubernetes.io/control-plane:NoSchedule` taint on a single-node cluster. A toleration alone does not select a node. |

If a Machine name and hostname differ, leave `machine` unset. The chart has no separate inventory lookup. A selector with no matching eligible node leaves the pod pending.

## Serving HTTPMessages

The chart includes the [HTTPMessage definition](chart/crds/httpmessages.yaml) and a small [controller](chart/controller.cjs). You can publish it to your own OCI registry and use the new resource in your instance.

From the Chomage repository root, replace `registry.example.org/community` with your repository prefix and publish the chart.

```sh
helm package applications/http/chart
helm push http-1.1.0.tgz oci://registry.example.org/community/charts
```

1. Copy [controller.yaml](examples/controller.yaml) into your instance and use the same prefix for the Registry. Commit and push your declarations to `main`. For a private registry, use [`chomage create registry`](../../docs/cli/create.md) to set up the pull credential.
2. From the instance root, run `chomage create application-api`. Select `greetings` and keep the chart version. Review the digest and the HTTPMessage definition before publishing.
3. Set `spec.controller: true` on the resulting ApplicationAPI named `greetings`. Commit and push the change, then run `chomage`. Bootstrap installs the definition and grants the isolated Application access to its resources in `chomage-apps`.
4. Copy [hello.yaml](examples/hello.yaml) into your instance, run `chomage --validate`, then commit and push. From a workload in your cluster, read `http://greetings.chomage-app-greetings/messages/hello.txt` or its French translation at `/messages/hello/fr.txt`.

With `serveMessages` enabled, a non-root Node.js process reads HTTPMessages every 15 seconds using a projected ServiceAccount token. It serves `spec.message` at `/messages/<name>.txt` and each entry in `spec.translations` at `/messages/<name>/<language>.txt`. Set `spec.enabled: false` or remove the declaration to withdraw the endpoints.

The chart’s own `/message.txt` stays available while bootstrap prepares access. Message endpoints return HTTP 503 until the first complete list. A temporary read failure leaves the last complete list in use. If Kubernetes denies access with HTTP 401 or 403, the controller stops serving those messages.

## Offline check

With Helm, PyYAML and Node.js 22 or later installed, run the following command from the product repository root.

```sh
python3 applications/http/chart-tests/check.py
```

The test lints and packages the chart, renders both examples and checks scheduling, isolation, schema validation and message reconciliation. It does not contact a cluster.
