# DNS

Publish records in an existing zone or follow the addresses of an
[Edge](../edge/README.md). A [Domain](domain.md)
selects the provider. Each [DNSBinding](dns-binding.md)
contributes values at one hostname. Raw records work without Edge.

## Install

Run `chomage add dns`, select the chart repository and tag, then review
and push the commit. Installation requires no provider credentials.

```yaml
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: dns
spec:
  repositoryRef: {name: official}
  chart: dns
  digest: "sha256:<64 hexadecimal characters>"
```

The chart installs the cluster-scoped CRDs and one controller. Wait for
both CRDs and the deployment before declaring a zone.

```sh
kubectl wait --for=condition=Established crd/domains.dns.chomage.dev crd/dnsbindings.dns.chomage.dev
kubectl -n chomage-system rollout status deployment/dns
```

## Configure a zone

1. Run `chomage add dns` again and choose `domain`. Enter the zone and
   provider. Enter the name of a Credential shared with the cluster operator
   or press Enter to [create one](domain.md#provider-credentials).
2. Choose `binding` on subsequent runs to publish records. Review the
   changes, run `chomage doctor` and push.

Only `Domain.spec.credentials` selects the Credential. Adding a zone or
changing its Credential leaves the DNS Package unchanged. To upgrade an
older installation, pin the new chart digest and remove the old
`spec.values.credentials` list in the same commit. Check the Credential
references on all existing Domains before upgrading.

## Access and rotation

DNS creates one Secret per Domain in the installation namespace, even
when several Domains reference the same Credential. For example, Domain
`example.com` owns Secret `dns-example.com`. For names too long for the
prefix, DNS uses the Domain UID instead. The operator reads the
`credentials.chomage.dev/provider` annotation and fills `data.provider`.

The DNS service account can get, create and delete Secrets throughout
the installation namespace. DNS checks ownership before using or deleting
a Secret. It can also list and watch Domains and DNSBindings, update
their status, and get and watch Edges cluster-wide.

**Restrict Domain writes to trusted operators.** A Domain writer can
request any Credential the operator can decrypt. Protect access to the
DNS service account and its Secrets accordingly. Binding writers can
publish records in declared zones. Use zone-scoped provider tokens and
one DNS installation per cluster.

To rotate a token, update the encrypted Credential or point the Domain
at a new one. Changing the reference replaces that Domain's Secret.
Kubernetes removes the Secret when its owning Domain is deleted. Deleting a Credential alone can leave a previously
projected value in place. Revoke obsolete tokens with the provider.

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

- For `CredentialUnavailable`, check the Domain reference, the operator's
  decryption access and the controller's access to its Secret. Allow time
  for the operator to fill a new key. For `InvalidCredential`, check the YAML map.
- For `ZoneUnavailable`, check the exact zone name, account, zone filters
  and list permissions. For `DomainUnavailable`, check the hostname suffix.
- For `ReadFailed`, `ApplyFailed` or `VerifyFailed`, inspect provider permissions,
  change history, rate limits and support for the requested record and TTL.
  DNS retries on the next pass. Provider logs are suppressed to protect secrets.
- For `PartialEdge` or `EdgeUnavailable`, inspect the Edge and node observations.

## Remove

Delete the live DNSBinding to stop reconciliation. GitSync can retain live
resources when YAML disappears. Removing a binding, Domain or the application
leaves published records in place. Remove obsolete values at the provider
after reconciliation stops. Follow the [Package removal guide](../../resources/packages.chomage.dev/package.md#flux)
to uninstall the controller. Helm retains CRDs. Revoke unused provider tokens.
