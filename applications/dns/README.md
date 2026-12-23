# DNS Application

[Installation and status](docs/README.md) · [Design](DESIGN.md) · [Provider verification](VERIFICATION.md)

The [operator](operator/) maintains protected DNSEndpoints, checks the complete answer sets and their TXT ownership markers, and delegates provider reads and writes to [ExternalDNS](internal/webhook/). See [credential custody](DESIGN.md#credential-custody) for the mounted Key format and [delivery](DESIGN.md#5-delivery-and-authority) for the permissions assumed by the chart.

## Check the standalone directory

Use Go 1.26.5 or newer, Helm 3 and Python 3 with PyYAML. From this directory or a copy named `dns` outside the platform checkout, run

```sh
GOWORK=off go test -mod=readonly -buildvcs=false ./...
GOWORK=off go build -mod=readonly -buildvcs=false ./...
python3 chart-tests/check.py
```

Set `EXTERNAL_DNS_TEST_BINARY` to the absolute path of the pinned executable to run the five-type in-memory round trip as part of the Go tests.

The chart check injects a synthetic controller image digest in a temporary chart, packages the archive, verifies both public CRDs and the upstream file, and checks the rendered Deployment and rejection of unsupported settings. It never pulls an image or contacts a cluster.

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

Review the image digest, upstream CRD, source behavior, flag profile and live verification prerequisites together on upgrades. Only the two public DNS declarations belong under `chart/crds/`. The upstream definition stays outside ordinary sync and requires separate bootstrap approval for a digest-pinned Application. The chart deploys the DNS controller. The Containerfile copies the pinned ExternalDNS executable into the controller image. The operator runs it in webhook server mode with the selected credential.

## Remaining checks

On an authorized compatible instance, follow the [installation example](docs/README.md) to check one-commit installation, delegated definitions, the UID-specific account and status updates through Flux. Confirm that identity replacement denies old grants and that removing the declarations and chart retains the definitions. Separately verify [provider ownership and recovery](VERIFICATION.md) before authorizing provider changes.
