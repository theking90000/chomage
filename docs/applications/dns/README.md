# DNS

Publish records in an existing zone or follow the addresses of an
[Edge](../edge/README.md). A [Domain](domain.md)
selects the provider. Each [DNSBinding](dns-binding.md)
contributes values at one hostname. Raw records work without Edge.

## Installation

```sh
chomage add dns
```

Use the [official repository and chart digest](../README.md#declare-a-package-in-yaml) for the YAML alternative.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: dns
spec:
  repositoryRef: {name: official}
  chart: dns
  digest: "sha256:<64 hexadecimal characters>"
```

## Publish a fixed address

Suppose a rented server hosts a website at a fixed public IPv4 address. You already own a zone at Cloudflare. DNS can point a hostname there even if that server runs outside the cluster. DNS changes the record only. The server still needs to accept the traffic.

The operator must be able to decrypt the provider credential. Use [GitSync](../../init-example.md#sync-from-git) to publish the encrypted declaration and the DNS resources. **Restrict access to the zone before publishing.** Records remain at the provider when a binding is deleted.

After declaring the Package, run `chomage add dns` again and choose `domain`. Enter the zone and `cloudflare`. At the credential prompt, create `example-dns`, share it with the operator and paste a zone-scoped token with zone read and DNS edit access at the hidden prompt. Keep the token out of YAML. See [provider credentials](domain.md#provider-credentials) for other providers.

Choose `binding` on the next run or edit the declarations directly. Replace the example zone and documentation address with your own.

```yaml
apiVersion: dns.chomage.dev/v1
kind: Domain
metadata:
  name: example.com
spec:
  provider: cloudflare
  credentials: example-dns
---
apiVersion: dns.chomage.dev/v1
kind: DNSBinding
metadata:
  name: website
spec:
  name: www.example.com
  record:
    type: A
    value: "192.0.2.10"
```

After synchronization, the Domain should report `Ready` and the binding `Published` for their current generations. Check the A record in the provider's zone. Resolver caches can keep serving earlier values until their TTL expires.

## Follow an Edge

To follow machines instead, replace the entire `record` block with `edge: public` for an [Edge](../edge/README.md) named `public`. Check its addresses first. DNS also publishes private addresses. A stale observation preserves previously published values. Removing a member explicitly withdraws its owned address unless another binding needs it. See [record ownership](dns-binding.md#ownership).

## Access and rotation

**Restrict Domain writes to trusted operators.** A Domain writer can
request any Credential the operator can decrypt. Protect access to the
DNS service account and its Secrets accordingly. Binding writers can
publish records in declared zones. Use zone-scoped provider tokens and
one DNS installation per cluster.

To rotate a token, update the encrypted Credential or point the Domain
at a new one. Changing the reference replaces that Domain's Secret.
Kubernetes removes the Secret when its owning Domain is deleted. Deleting a Credential alone can leave a previously
projected value in place. Revoke obsolete tokens with the provider.

## Remove

Remove the DNSBinding from Git. Reconciliation stops when Flux prunes
the binding. Removing a binding, Domain or the application
leaves published records in place. Remove obsolete values at the provider
after reconciliation stops. Follow the [Package removal guide](../../resources/packages.chomage.dev/package.md#flux)
to uninstall the controller. Helm retains CRDs. Revoke unused provider tokens.
