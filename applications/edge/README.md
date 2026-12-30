# Edge

See the [installation guide](../../docs/applications/edge/README.md) and
[member contract](../../docs/applications/edge/edge.md).

Each DaemonSet pod reads its node name from the Downward API and polls
cluster-scoped Edge declarations and the host network every ten seconds.
It also watches Edge declarations to pick up spec changes sooner. The timer
continues to catch local network changes and missed events.
It applies only its keyed observation to the status subresource. A stable
field manager per node allows replacement pods to resume ownership. The UID
guards against recreation and the observed generation guards consumers
against a concurrent spec edit. Never force field conflicts.

Run from the repository root.

```sh
go test ./applications/edge/... ./cmd/chomage
docker build -t edge:test -f applications/edge/Dockerfile .
helm lint applications/edge/chart --strict --set image=edge:test
helm template edge applications/edge/chart --include-crds \
  --namespace chomage-system --set image=edge:test
```

CI also builds with `SOURCE=prebuilt` and a context containing
`amd64/edge` and `arm64/edge`. It pins the published image in chart values.
The chart includes the CRD in `chart/crds`. Review schema changes separately
before an upgrade.

In a disposable cluster, use `chomage add edge` and push the resulting
`Package/edge` declaration as described in the installation guide. Wait for
the Edge CRD and DaemonSet before running the ownership test. The test
creates a uniquely named Edge and removes it by UID. It verifies concurrent
writes and withdrawal against the API server's actual merge semantics.

```sh
EDGE_TEST_KUBECONFIG="$KUBECONFIG" go test -count=1 ./applications/edge -run TestStatusOwnership
```

Declare an Edge with a local address and check its status twice within
30 seconds. An unchanged pass should preserve the resource version.
Remove the address or change the selector to verify that the agent
withdraws the previous result. Stop a pod and verify that consumers reject
the observation after 90 seconds if no replacement reports.
