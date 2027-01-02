# Metrics chart

See the [operator guide](../../docs/applications/metrics.md) for discovery,
storage and verification. The chart runs the upstream Prometheus image
directly. The service account can list and watch pods in the configured
namespaces, list and watch nodes cluster-wide and get `nodes/metrics`.
Updating the config replaces the single writer.

Check the multi-platform manifest digest for the release on
[Quay](https://quay.io/repository/prometheus/prometheus?tab=tags)
and update the image, appVersion and guide together.

```sh
helm lint chart --strict
go test .
helm template metrics chart --set storageClassName=local-ssd --show-only templates/config.yaml | yq -r '.data["prometheus.yml"]' > /tmp/prometheus.yml
promtool check config /tmp/prometheus.yml
helm package chart --destination /tmp
```
