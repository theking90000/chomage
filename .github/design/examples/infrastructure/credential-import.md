# Add the DNS token from a dashboard

[Design](../../README.md) / [Infrastructure example](README.md) / Worked example

The deployment is already running. A writer has committed the DNS
application with a reference to `dns-provider-1`. Its provider requires a
specific existing token. The operator's original computer is offline.

```text
   Protected recipient bindings        Operator supplies token once
                 |                                  |
                 +-------------> Trusted editor <----+
                                      |
                              seal in memory
                                      |
                                      v
                         Authorized Git publication
                                      |
                           accepted Key declaration
                                      |
                           pull into target scope
                                      v
                       Resources --> DNS agent --> Provider
```

## What has to be true before the edit?

- The editor can authenticate the intended DNS workload's public recipient
  and an independent recovery recipient. It knows the approved account
  and purpose. Neither private decryption key is required to seal data.
- The operator is allowed to supply this credential. The editor and
  everyone able to substitute its code are trusted for the plaintext they
  can observe. The Git writer can be a separate actor that receives only
  the sealed change.
- The publishing path can validate and commit the exact permitted change.
  Its authority over declarations cannot be used to replace its own trust
  anchors or arbitrarily nominate decryption recipients.
- The target can obtain approved changes and its own opening capability
  independently. A publisher that requires the missing DNS token to fetch
  the first copy would deadlock.

## What changes?

The editor seals the supplied token for the approved recipients. The
writer commits the new immutable [Key](credentials.md). The DNS application
already references that version, so the edit requires no application
change. The dashboard observes publication and adoption through their
respective owners.

Only the ordinary Git publisher writes the declared Key into Resources.
Refreshing a page, repeating a pass or starting a replacement instance
does not ask the operator for a new provider token.

## Interrupt the operation

| Stop here | What the next observation should establish |
|---|---|
| Before Git accepts the change | No new declaration is active. The operator may have to supply the material again. |
| After a lost push reply | Check accepted history and the exact version before attempting another publication. |
| After acceptance, before the first pull | Another publisher can obtain the sealed declaration. No reverse synchronization is needed. |
| After the target is destroyed | Recover the accepted revision and use the independent recovery recipient to provision a verified replacement. |

The most valuable test is the third row followed immediately by the fourth.
Recovery must work even if no workload ever read the published Key.
An independently trusted seal and a recovery check matter here. A recipient
that can open its own copy cannot infer who else was included.

See [indirect access](indirect-access.md) for what a compromised editor
or workload writer could cause.
