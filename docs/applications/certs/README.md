# Certs

Certs issues and renews TLS certificates for names in a managed DNS zone.
Applications read a Kubernetes TLS Secret in their namespace. DNS-01 works
without Edge, Ingress or an open HTTP port.

## Install

1. Install [DNS](../dns/README.md) and verify your public
   [Domain](../dns/domain.md). Allow time for TXT propagation.
2. Install [cert-manager](https://cert-manager.io/docs/installation/helm/)
   once with its CRDs, webhook and CA injector. Use the standard controller
   ServiceAccount `cert-manager` in namespace `cert-manager`. For example:

   ```sh
   helm install cert-manager oci://quay.io/jetstack/charts/cert-manager \
     --version v1.21.1 --namespace cert-manager --create-namespace \
     --set crds.enabled=true --wait
   ```

3. Run `chomage add certs`. Choose the chart repository and tag, enter the
   account email and accept the default server or enter an HTTPS ACME
   directory URL. Review and push the commit. Install once per cluster.
4. Check the issuer and solver, then commit a namespaced
   [Certificate](certificate.md) in a separate sync.

```sh
kubectl wait --for=condition=Available apiservice/v1alpha1.acme.chomage.dev --timeout=180s
kubectl wait --for=condition=Ready clusterissuer/chomage-certs --timeout=180s
```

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

## Access and troubleshooting

Use a trusted cluster. Restrict permission to request Certificates or use
the ClusterIssuer to principals allowed to obtain certificates for **all**
managed zones. Restrict write access to Domains, DNSBindings and the solver
API too. The zone check does not enforce tenant isolation. The controller
can create and update cert-manager Certificates across namespaces. Only
the solver needs DNSBinding write access. Neither needs provider credentials
or API access to read Secrets.

For a missing solver, check the APIService conditions, control plane access
to the solver on TCP 8443, CA injection and the solver Deployment. For an
unready issuer, inspect `kubectl describe clusterissuer chomage-certs`.
For pending validation, inspect cert-manager Challenges and the generated
[DNSBindings](../dns/dns-binding.md). Check public TXT visibility with
`dig +short TXT _acme-challenge.example.com`.

The solver deletes its temporary DNSBinding on cleanup. The current DNS
release retains published records on deletion. Check for stale challenge
values at the provider and remove only completed challenge values. Preserve
other TXT values at the same name.

## Removal

Delete Chomage Certificates explicitly and wait for pending Challenges to
finish cleanup before removing the Package. Removing YAML from Git alone
does not delete live resources. Check retained TLS and account Secrets
before deleting them. Helm retains the Chomage CRD. Apply schema upgrades
separately, and remove the CRD only after all declarations can be discarded.
Keep shared cert-manager and DNS installations while other users need them.
