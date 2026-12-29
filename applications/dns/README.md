# DNS

The shared controller watches Domain and DNSBinding generations and all Edge
updates, including status. Each pass lists Domains and DNSBindings and reads
referenced Edges. The 30-second fallback checks for drift and stale observations
even when no events arrive.

DNS creates one Secret per Domain in the release namespace. The operator
fills `data.provider` from the `credentials.chomage.dev/provider` annotation.
DNS replaces the Secret when the reference changes. Kubernetes garbage
collects the Secret when its owning Domain is deleted.

A short-lived child of the same executable initializes the ExternalDNS
provider per zone. The parent supplies only that provider's environment
and exchanges JSON over pipes. Each pass reads the provider and checks
writes before saving ownership through the status subresource.

See the [installation guide](../../docs/applications/dns/README.md) for credential
formats, verification and the limits of shared record sets.

From the repository root, run

```sh
go test ./applications/dns/... ./cmd/chomage
helm lint applications/dns/chart --set image=example
helm template smoke applications/dns/chart --include-crds --set image=example
docker build -f applications/dns/Dockerfile -t dns .
```

The provider tests use local HTTP responses and dummy credentials. When
updating ExternalDNS, check the change payloads as well as read-back for
each provider. Some drivers update unchanged targets or filter record types.
