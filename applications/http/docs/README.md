# HTTP

[welcome.yaml](../examples/welcome.yaml) declares the [HTTP chart](../chart/) from the [`chomage` Registry](../../../docs/resources/core/registry.md#example). Copy the [Application](../../../docs/resources/core/application.md#example) into your instance, run `chomage --validate` from its root, then commit and push to `main`.

The chart serves the public `spec.values.message` at `/message.txt` on a ClusterIP Service. For a release named `welcome` in the same namespace, the in-cluster address is `http://welcome/message.txt`. A message edit updates the ConfigMap. Kubelet refreshes the mounted file asynchronously, so check the HTTP response separately from the reconciled Git revision.

By default, the single non-root BusyBox pod uses the pinned multi-architecture digest, requests 5 millicores and 16 MiB of memory, and has no API token, persistent storage or external endpoint. Treat every message as readable by other workloads with network access to the Service.

| Value under `spec.values` | Behavior |
| --- | --- |
| `message` | One nonempty line of public text, at most 200 UTF-8 bytes |
| `machine` | Omit for normal scheduling. To select a node, use a Machine resource name that also equals the verified `kubernetes.io/hostname` label. The chart uses that exact value as its selector. |
| `serveMessages` | Set to `true` to serve [HTTPMessages](resources/http-message.md) in addition to the chart’s own message. Defaults to `false`. |
| `tolerateControlPlane` | Defaults to `false`. Set to `true` to tolerate the `node-role.kubernetes.io/control-plane:NoSchedule` taint on a single-node cluster. A toleration alone does not select a node. |

If a Machine name and hostname differ, leave `machine` unset. The chart has no separate inventory lookup. A selector with no matching eligible node leaves the pod pending.

## Serving HTTPMessages

The chart includes the [HTTPMessage definition](../chart/crds/httpmessages.yaml) and a small [controller](../chart/controller.cjs). You can publish it to your own OCI registry and use the new resource in your instance.

Choose either `welcome` or `greetings` for one cluster. Both charts supply the `http.example.org` API group, even when `serveMessages` is disabled. Only one Application can own the group.

1. Copy [controller.yaml](../examples/controller.yaml) and [hello.yaml](../examples/hello.yaml) into your instance and set the Registry prefix to the repository hosting your [published chart](../README.md#publish-the-chart). For a private registry, use [`chomage create registry`](../../../docs/cli/create.md) to set up the pull credential.
2. From the instance root, run `chomage --validate`, then commit and push your declarations to `main`. To [check the message offline](../../../docs/cli/validate.md#resources-supplied-by-an-application), add `--schemas /path/to/chomage/applications/http/chart/crds`.
3. If the [Registry](../../../docs/resources/core/registry.md) is new, review `chomage --plan` and run `chomage` to approve it. Flux installs the HTTPMessage definition and the [access controller](../../../docs/applications/core.md#workload-access) reconciles access for Flux and the isolated Application.
4. From a workload in your cluster, read `http://greetings.chomage-app-greetings/messages/hello.txt` or its French translation at `/messages/hello/fr.txt`.

[HTTPMessage](resources/http-message.md) describes the response paths and how to diagnose stale messages.

## Removal

Remove HTTPMessage declarations first and check that their paths return HTTP 404. Remove the Application from Git to uninstall the Service, controller and message ConfigMap. The namespace and resource definition are retained. The chart stores no persistent data.
