# Private HTTP application

[welcome.yaml](examples/welcome.yaml) declares the [HTTP chart](chart/) from the [`chomage` Registry](../../docs/resources/core/registry.md#example). Copy the [Application](../../docs/resources/core/application.md#example) into your instance, run `chomage --validate` from its root, then commit and push to `main`.

The chart serves the public `spec.values.message` at `/message.txt` on a ClusterIP Service. For a release named `welcome` in the same namespace, the in-cluster address is `http://welcome/message.txt`. A message edit updates the ConfigMap. Kubelet refreshes the mounted file asynchronously, so check the HTTP response separately from the reconciled Git revision.

The single non-root BusyBox pod uses the pinned multi-architecture digest, requests 5 millicores and 16 MiB of memory, and has no API token, persistent storage or external endpoint. Treat every message as readable by other workloads with network access to the Service.

| Value under `spec.values` | Behavior |
| --- | --- |
| `message` | One nonempty line of public text, at most 200 UTF-8 bytes |
| `machine` | Omit for normal scheduling. To select a node, use a Machine resource name that also equals the verified `kubernetes.io/hostname` label. The chart uses that exact value as its selector. |
| `tolerateControlPlane` | Defaults to `false`. Set to `true` to tolerate the `node-role.kubernetes.io/control-plane:NoSchedule` taint on a single-node cluster. A toleration alone does not select a node. |

If a Machine name and hostname differ, leave `machine` unset. The chart has no separate inventory lookup. A selector with no matching eligible node leaves the pod pending.

The [HTTPMessage definition](testdata/httpmessages.yaml) is a test fixture for the resource catalog. Neither the chart nor the distribution installs it.

## Offline check

With Helm and PyYAML installed, run the following command from the product repository root.

```sh
python3 applications/http/chart-tests/check.py
```

The test lints and packages the chart, renders the example’s public values and checks scheduling, rollout behavior, isolation and schema validation. It does not contact a cluster.
