# Can the installation repair itself?

[Design](../../README.md) / [Infrastructure example](README.md) / [One arrangement](arrangement.md)

Keep the accepted revision unchanged. The computer that installed the
publisher is off. A client reports that `notes.example.test` no longer
answers. Which observation can enable which repair?

```text
  Client sees failure
          |
          +---- name resolves? -----> provider record and resolver
          +---- TLS works? ---------> served certificate and issuer
          +---- correct route? -----> selected service and endpoint
          +---- note readable? -----> workload and dataset
```

These are diagnostic questions. Each responsible owner can keep observing
and correcting its own condition without waiting for the client report.

## Vary the fault while keeping the symptom

| Fault introduced | Who can see a difference? | What should remain untouched? |
|---|---|---|
| Delete an owned address from the provider | The name owner sees its desired set differ from the actual record | Stored certificate, release and data |
| The edge keeps serving an old certificate | The endpoint owner sees adoption differ from the selected certificate | A valid issued replacement and DNS addresses |
| A workload exits | The native supervisor sees missing capacity | Source revision and credential version |
| The application loses its intended database | The data or binding owner can investigate the selected target | Surviving data, other databases and unrelated privileges |
| An external route stops carrying traffic | An observer on the affected path can expose the loss | Healthy application instances until evidence connects them to the fault |

A failed client request cannot authorize all of these repairs. A working
client request cannot establish that every backup or future renewal
is healthy.

## One failure nobody can correct

The external route belongs to a provider. The provider reports a healthy
internal path. No participant has an independent way to reroute traffic
or change the provider's configuration.

The team can detect the interruption, report the affected audience and
notify the provider. That is the honest limit of this arrangement.
Adding another monitor does not change it. To promise autonomous
restoration, qualify another route and an owner that can verify when a
switch is permitted, or obtain a stronger service guarantee.

See [who reconciles the whole](../../composition/whole.md) and
[how a partially observed change appears](diagnosis.md).
