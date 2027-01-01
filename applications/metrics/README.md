# Metrics chart

See the [operator guide](../../docs/applications/metrics.md) for discovery,
storage and verification. The chart runs the upstream Prometheus image
directly. It owns one pod discovery job and grants only list and watch on
pods. Updating the config replaces the single writer.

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
