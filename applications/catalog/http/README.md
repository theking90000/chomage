# Private HTTP application

[welcome.yaml](examples/welcome.yaml) declares one `chomage.dev/v1` Application. It selects the [http chart](chart/) at version `1.0.0`. The file can live anywhere in the instance repository or share a YAML stream with other documents.

The chart serves the public `spec.values.message` at `/message.txt` on a ClusterIP Service. For a release named `welcome` in the same namespace, the in-cluster address is `http://welcome/message.txt`. A message edit updates the ConfigMap. Kubelet refreshes the mounted file asynchronously, so check the HTTP response separately from the reconciled Git revision.

The single non-root BusyBox pod uses the pinned multi-architecture digest, requests 5 millicores and 16 MiB of memory, and has no API token, persistent storage or external endpoint. Treat every message as readable by other workloads with network access to the Service.

| Value under `spec.values` | Behavior |
| --- | --- |
| `message` | One nonempty line of public text, at most 200 UTF-8 bytes |
| `machine` | Omit for normal scheduling. To select a node, use a Machine resource name that also equals the verified `kubernetes.io/hostname` label. The chart uses that exact value as its selector. |
| `tolerateControlPlane` | Defaults to `false`. Set to `true` to tolerate the `node-role.kubernetes.io/control-plane:NoSchedule` taint on a single-node cluster. A toleration alone does not select a node. |

If a Machine name and hostname differ, leave `machine` unset. The chart has no separate inventory lookup. A selector with no matching eligible node leaves the pod pending.

## Offline check

With Helm and PyYAML installed, run the following command from the product repository root.

```sh
python3 applications/catalog/http/chart-tests/check.py
```

The test lints and packages the chart, renders the example’s public values and checks scheduling, rollout behavior, isolation and schema validation. It does not contact a cluster.
