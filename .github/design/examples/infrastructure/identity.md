# Which actor does the evidence identify?

[Design](../../README.md) / [Infrastructure example](README.md) / Identity

A useful identity has meaning to a particular verifier. Follow one DNS
update through three interactions. The same process can appear under a
different identity at each boundary.

```text
  DNS agent -- authenticated request --> Resources
              workload principal

  DNS agent -- opens sealed material --> Cryptography
              private decryption capability

  DNS agent -- updates one record ----> DNS provider
              provider account
```

A public key can select an encryption recipient. An authenticated API
session identifies a caller to that API. The provider recognizes its own
account. None of these facts alone proves the other two belong together.

| Question | Answer at the provider |
|---|---|
| Which identity does it recognize? | The team account making this request |
| Which credential establishes access? | The current provider token presented by the holder |
| What authority is in effect? | The operations the provider permits that account to perform |

The team may authorize the holder to change only one name while the
provider permits changes to an entire zone. The difference is real
exposure. Identify a boundary that can enforce the narrower limit or
account for the full power of the token.

## Who establishes the association?

| Fact needed | Source of evidence | What it cannot decide on its own |
|---|---|---|
| Which process can act as this principal? | The trusted host or workload assignment owner | Which records it should change |
| Who issued this request? | The receiving service, using its authenticated session | Whether the proposed operation is appropriate |
| Who can open this sealed version? | The approved custody plan and possession of the matching private capability | Whether the provider still accepts that credential |
| Which provider identity and rights does it represent? | A trusted provider observation or independently enforced restriction | Who may direct the agent |

Trust an assignment only for the lifetime, code and scope it actually
covers. If any process sharing an account can exercise the same authority,
treat that set of processes as one effective holder. If the deployment
requires isolation, establish it before granting the narrower access.

## Change one fact at a time

- **Restart a process.** Establish the new session. Old proof of a running
  caller may no longer apply even when its logical purpose is unchanged.
- **Rotate the token.** Identify the same provider account and verify the
  replacement's actual scope. A name match alone is insufficient.
- **Change the approved recipient.** A new public key needs an independently
  authenticated binding. A request to replace the key cannot authorize
  the replacement.
- **Move an agent.** Re-establish its access at the destination and check
  what the previous holder can still do.

## Is an identity reconciler necessary?

Use the issuer already responsible for the identity. If the missing
condition is a durable association between a workload and a principal
across independent issuers, identify the verifier that could actually
prove it. Until that is known, a generic Identity declaration would supply
a name without resolving the trust question.

See [opening and renewing a session](session.md),
[the environment](environment.md) and [authority over effects](permission.md).
