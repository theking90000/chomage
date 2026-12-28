# What a credential reference means

[Design](../../README.md) / [Infrastructure example](README.md) / Credential custody

The DNS agent needs `dns-provider-1` for one provider account. Its domain
decides which version to use and how to verify the result. It should not
need to know where a dashboard runs, how a checkout was obtained or which
other agents are running.

```text
  DNS declaration ---- exact reference ----+
                                           v
  Trusted source binding -----------> Resolve this version
                                           |
                       +-------------------+-------------------+
                       v                                       v
               Sealed Key record                     External secret store
               Approved recipient                    Authenticated workload
                       |                                       |
                       +-------------------+-------------------+
                                           v
                                  DNS provider operation
```

The two paths are deployment choices. Select one explicitly for a given
purpose and scope. If it becomes unavailable, report the dependency. A
failed online read cannot trigger use of broader recovery powers.

## Who owns what?

| Effect | Owner |
|---|---|
| Decide the provider account, allowed purpose, version and adoption test | Domain using the credential |
| Verify the real recipient and its effective access | Independently trusted assignment and custody owners |
| Seal or open material for that purpose | Credentials library using the cryptographic operations available to its holder |
| Preserve an approved sealed declaration | Authorized writer and its durable source |
| Serve the Key schema where used | Credentials definition owner |
| Publish the selected encrypted declarations | Ordinary source publisher |
| Provide a native interface for an unmodified application | One [application credential owner](application-secrets.md) |
| Issue or revoke effective provider access | The provider and its authorized domain owner |

## Minimal Git-backed contract

An illustrative version of the encrypted declaration looks like this.

```yaml
apiVersion: credentials.chomage.dev/v1
kind: Key
metadata:
  name: dns-provider-1
spec:
  owner: dns/zone-example
  sealed: <encrypted material>
```

The example owner stands for a durable purpose in a specific trust scope.
An approved binding must cover the exact version, purpose, provider and
recipients. The visible fields cannot certify that binding themselves.
Preserve the originating evidence through publication. Never infer the
active credential from creation order or a name prefix.

Keep the version immutable. New material or a changed set of recipients
needs a new protected record. Keep reusable plaintext out of declarations,
status, process arguments, logs and intermediate files. Open it only in
an approved holder for the required operation.

In this composition the Credentials reconciler maintains the Key definition.
It has no continuous reason to decrypt every Key. Direct resolution needs
no Delivery object. An external store can supply a deployment's entire
credential contract without introducing Key into that deployment.

See [import](credential-import.md), [creation](credential-creation.md)
and [rotation](credential-rotation.md).
