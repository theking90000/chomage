# Which owners should notice a change?

[Design](../../README.md) / [Infrastructure example](README.md) / [Ownership](ownership.md)

The service `notes.example.test` runs on capacity that includes `beacon`.
A management client reaches that host through a private network. The
public name is maintained from a verified serving address.

```text
      private member ----> management access ----> manage host
                                                        |
                                               capacity, if changed
                                                        v
      release request ---> serving workload -----> service endpoint
                                                        |
                                                  published name
```

The diagram shows potential influence. It gives the name owner no
reason to read a machine declaration or hold a transport key.

## Change one fact and keep everything else fixed

| Edit | Who must evaluate it? | What should stay quiet? |
|---|---|---|
| Choose another already permitted source member for inspection | The management client must verify the member, destination and fresh session | Host installation, workload release and public name |
| Replace the private path while the same verified public endpoint serves | The private route owners must preserve authorized reachability | Public DNS and the application's database binding |
| Correct a release value that leaves the service address unchanged | The release owner and consumers of the changed value | The provider's address records |
| Replace a serving address under the same name | The endpoint and name owners plus any affected routing or identity owners | The application's selected release and dataset |
| Change the author's editor without changing the accepted content or its trust | The authoring and publication boundary | Every effect already verified against the same effective intent |

A fresh observation is fine. Rewriting an unchanged effect or demanding
reapproval for a choice that did not change needs a separate reason.

## A case where the link is real

Suppose the public and private service actually use the same address.
A management route change now removes the public endpoint. The original
independence claim was wrong. The name owner still needs evidence of the
**serving address**, and the service owner needs a way to tell when that
address no longer works. Publishing a private member's entire configuration
to DNS would expose much more than the missing observation.

In a shared Resources arrangement, publish and consume the appropriate
public observation there. Otherwise rely on a selected native contract.
Keep the [management path](private-network.md) and
[public client path](service.md) independently testable.
