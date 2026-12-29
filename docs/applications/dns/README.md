# DNS

Publish records in an existing zone or follow the addresses of an
[Edge](../edge/README.md). A [Domain](domain.md)
selects the provider. Each [DNSBinding](dns-binding.md)
contributes values at one hostname. Raw records work without Edge.

## Install

1. Save the [provider variables](domain.md)
   in a private YAML file outside the checkout. Run `chomage credential add`,
   name it `example-dns` and share it with the cluster operator.
2. Run `chomage add dns`, select a chart tag and list the Credentials this
   installation can use. Review and push the commit. The resulting Package
   looks like this.

```yaml
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: dns
spec:
  repositoryRef: {name: official}
  chart: dns
  digest: "sha256:<64 hexadecimal characters>"
  values:
    credentials: [example-dns]
```

The chart installs the cluster-scoped CRDs and a single controller.
The operator projects the listed Credentials through a Secret. DNS has
no Secret API permissions. Its service account can list and watch Domains
and DNSBindings, update their status, and get and watch Edges cluster-wide.
Restrict changes to Domains, bindings, their status, Package values and
Credentials to trusted operators. Anyone who
can create bindings can publish in the declared zones. Use zone-scoped
tokens and one DNS installation per cluster.

3. Wait for the CRDs and deployment.

```sh
kubectl wait --for=condition=Established crd/domains.dns.chomage.dev crd/dnsbindings.dns.chomage.dev
kubectl -n chomage-system rollout status deployment/dns
```

4. Run `chomage add dns` again, choose `domain` and enter the zone,
   provider and Credential. Repeat with `binding` for each hostname and
   target. Review the changes, run `chomage doctor` and push.

## Verify and troubleshoot

```sh
kubectl get domains.dns.chomage.dev,dnsbindings.dns.chomage.dev
kubectl get dnsbinding website -o yaml
dig +short www.example.com A
```

DNS checks the provider at startup and within 30 seconds of each completed
pass. Domain and DNSBinding changes and Edge status updates can trigger
an earlier check. If Edge is absent, its watch can report a missing resource.
Raw bindings still work.

Compare `status.observedGeneration` with `metadata.generation`.
A binding reports
`Published` after the provider confirms the values. Resolver caches can take
longer. On failure, status retains the last verified contributions.

- For `CredentialUnavailable`, check the Package list, operator recipient
  and Secret projection. For `InvalidCredential`, check the YAML map.
- For `ZoneUnavailable`, check the exact zone name, account, zone filters
  and list permissions. For `DomainUnavailable`, check the hostname suffix.
- For `ReadFailed`, `ApplyFailed` or `VerifyFailed`, inspect provider permissions,
  change history, rate limits and support for the requested record and TTL.
  DNS retries on the next pass. Provider logs are suppressed to protect secrets.
- For `PartialEdge` or `EdgeUnavailable`, inspect the Edge and node observations.

## Remove

Wait for temporary TXT [bindings with cleanup enabled](dns-binding.md#ownership)
to finish deletion before removing their Domain or DNS.
Delete other live DNSBindings to stop reconciliation. GitSync can retain live
resources when YAML disappears. By default, removing a binding, Domain or the application
leaves published records in place. Remove obsolete values at the provider
after reconciliation stops. Follow the [Package removal guide](../../resources/packages.chomage.dev/package.md#flux)
to uninstall the controller. Helm retains CRDs. Revoke unused provider tokens.
