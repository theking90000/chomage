# DNS Application

[Installation and status](docs/README.md) · [Design](DESIGN.md) · [Provider verification](VERIFICATION.md)

The [operator](operator/) validates DNS declarations and reports the proposed record sets. ExternalDNS owns provider changes and TXT markers. The [DNSEndpoint handoff](operator/reconcile.go) requires verified zone and provider observations. The deployed controller has no source of those observations, so it leaves publication and withdrawal disabled pending [#76](https://github.com/theking90000/chomage/issues/76).

## Check the standalone directory

Use Go 1.26.5 or newer. From this directory or a copy named `dns` outside the platform checkout, run

```sh
GOWORK=off go test -mod=readonly -buildvcs=false ./...
GOWORK=off go build -mod=readonly -buildvcs=false ./...
```

## Package the release

The publisher discovers [release.json](release.json). The [Containerfile](Containerfile) builds from this directory alone. The publisher builds Linux amd64 and arm64 images, fills the chart’s `image.repository` and `image.digest` defaults and checks the packaged chart. The source values intentionally lack an unpublished image pin. To package a standalone copy with Helm 3 and yq, set `IMAGE_REPOSITORY` and `IMAGE_DIGEST` to the verified controller image repository and manifest digest. Run from the module root.

```sh
work=$(mktemp -d)
cp -R chart "$work/chart"
yq -i '.image.repository = strenv(IMAGE_REPOSITORY) | .image.digest = strenv(IMAGE_DIGEST)' "$work/chart/values.yaml"
helm lint --strict "$work/chart"
helm package "$work/chart" --destination "$work"
```

Verify the resulting archive and the controller image before independent publication. A real release needs a new chart version after any content change. Do not select DNS in the platform distribution. A release must remain optional.

## Maintain the dependency

The [upstream DNSEndpoint definition](chart/upstream/dnsendpoints.externaldns.k8s.io.yaml) is the unmodified [ExternalDNS v0.23.0 chart CRD](https://github.com/kubernetes-sigs/external-dns/blob/a10c5665a5bc30e7163eb17e853e317964500e99/charts/external-dns/crds/dnsendpoints.externaldns.k8s.io.yaml) under its [Apache license](chart/LICENSE.external-dns). It matches the standard CRD used for verification apart from the generator annotation. Its file hash is checked independently of the [chart’s ExternalDNS image pin](chart/Chart.yaml).

Review the image digest, upstream CRD, source behavior, flag profile and live verification prerequisites together on upgrades. Only the two public DNS declarations belong under `chart/crds/`. The upstream definition stays outside ordinary sync and requires separate bootstrap approval for a digest-pinned Application. The chart deploys only the DNS controller. It records the ExternalDNS image digest separately.

## Remaining checks

On an authorized compatible instance, follow the [installation example](docs/README.md) to check one-commit installation, delegated definitions, the UID-specific account and status updates through Flux. Confirm that identity replacement denies old grants and that removing the declarations and chart retains the definitions. Separately verify [provider ownership and recovery](VERIFICATION.md) before authorizing provider changes.
