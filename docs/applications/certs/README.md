# Certs

Certs issues and renews TLS certificates across DNS zones.
Applications read a Kubernetes TLS Secret in their namespace. DNS-01 works
without Edge, Ingress or an open HTTP port.

## Installation

```sh
chomage add certs
```

Use the [official repository and chart digest](../README.md#declare-a-package-in-yaml) for the YAML alternative.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: certs
spec:
  repositoryRef: {name: official}
  chart: certs
  digest: "sha256:<64 hexadecimal characters>"
  values:
    email: admin@example.com
```

Certs includes cert-manager. Migrate an existing independent installation before enabling this Package. Use one installation per cluster.

## Package values

Set `spec.values.email` to the ACME account contact. The default `server` is the production Let's Encrypt directory. For testing, use `https://acme-staging-v02.api.letsencrypt.org/directory`.

Omit `server` for production. The chart selects a separate ACME account
Secret per directory. Changing the server does not force existing certificates
to renew. Use a separate test Certificate and Secret for staging. Staging
certificates are untrusted.

## Request a certificate

Declare a namespaced [Certificate](certificate.md) with the names you need.
Certs creates a [DNSBinding](../dns/dns-binding.md) for each DNS-01 challenge.
[DNS](../dns/README.md) selects the zone and publishes the TXT value.
cert-manager checks propagation before requesting ACME validation.

## Access

Limit requests to principals trusted to obtain certificates for **all** managed zones. Restrict changes to DNSBindings and access to the issuer.

The solver deletes its temporary DNSBinding after validation.
[DNS retains published records](../dns/dns-binding.md#ownership) when a
binding is deleted. Check for stale challenge values at the provider.
Preserve any TXT values still in use.

## Monitor certificates

The chart publishes **Certificates** in Grafana's **Chomage** folder.
The dashboard uses [Chomage Prometheus](../metrics.md#view-metrics-in-grafana).
Include `cert-manager` in both Prometheus scraping and
[Grafana discovery](../grafana/discovery.md) if you restrict their scope.
Grafana also needs to watch `chomage-metrics` for the shared data source.
Certificate issuance works without either application.

Check readiness, expiry and scheduled renewal for the certificates observed
by cert-manager. The dashboard identifies each certificate by its own
namespace and name. **Next expiry** turns orange below 14 days and red
below 7 days. Missing dates do not contribute to the countdowns. Run
`up{namespace="cert-manager"}` in Explore to check scrape health before
interpreting an empty panel.

## Removal

Delete Chomage Certificates and wait for pending Challenges and temporary
DNSBindings to finish cleanup. Removing `Package/certs` also uninstalls
the bundled cert-manager workloads. Check for other consumers first. Follow the
[Package removal guide](../../resources/packages.chomage.dev/package.md#flux).
Helm retains the CRDs and the cert-manager namespace. Check retained TLS and account Secrets before deleting them.
