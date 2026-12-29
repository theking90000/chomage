# Certs

Certs issues and renews TLS certificates for names in a managed DNS zone.
Applications read a Kubernetes TLS Secret in their namespace. DNS-01 works
without Edge, Ingress or an open HTTP port.

## Install

Declare one `Package/certs` per cluster. Run `chomage add certs` to
choose the chart and ACME account, then review and push the commit.
The Package installs and manages cert-manager, the issuer, the Certs
controller and the DNS-01 solver. A cluster with an existing independent
cert-manager installation needs a migration before enabling this Package.

## Package values

The default server is Let's Encrypt production. Test with staging first.

```yaml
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
    server: https://acme-staging-v02.api.letsencrypt.org/directory
```

Omit `server` for production. The chart selects a separate ACME account
Secret per directory. Changing the server does not force existing certificates
to renew. Use a separate test Certificate and Secret for staging. Staging
certificates are untrusted.

## Request a certificate

Declare a public [Domain](../dns/domain.md) managed by [DNS](../dns/README.md)
and a namespaced [Certificate](certificate.md). During issuance, Certs
requests a TXT record through DNS and cert-manager checks propagation
before asking the ACME server to validate the name.

## Access and troubleshooting

Use a trusted cluster. Restrict permission to request Certificates or use
the ClusterIssuer to principals allowed to obtain certificates for **all**
managed zones. Restrict write access to Domains, DNSBindings and the solver
API too. The zone check does not enforce tenant isolation. The controller
can create and update cert-manager Certificates across namespaces. Only
the solver needs DNSBinding write access. Neither needs provider credentials
or API access to read Secrets.

The Package includes cert-manager. To check the installation, run

```sh
kubectl -n cert-manager get deployments
kubectl get apiservice v1alpha1.acme.chomage.dev
kubectl get clusterissuer chomage-certs
```

For a missing solver, check the APIService conditions, control plane access
to the solver on TCP 8443, CA injection and the solver Deployment. For an
unready issuer, inspect `kubectl describe clusterissuer chomage-certs`.
For pending validation, inspect cert-manager Challenges and the generated
[DNSBindings](../dns/dns-binding.md). Check public TXT visibility with
`dig +short TXT _acme-challenge.example.com`.

The solver deletes its temporary DNSBinding after validation.
[DNS retains published records](../dns/dns-binding.md#ownership) when a
binding is deleted. Check for stale challenge values at the provider.
Preserve any TXT values still in use.

## Removal

Delete Chomage Certificates and wait for pending Challenges and temporary
DNSBindings to finish cleanup. Removing `Package/certs` also uninstalls
the bundled cert-manager workloads. Check for other consumers first. Follow the
[Package removal guide](../../resources/packages.chomage.dev/package.md#flux).
Removing YAML from Git alone does not delete live resources. Helm retains
the CRDs and the cert-manager namespace. Check retained TLS and account Secrets before deleting them.
