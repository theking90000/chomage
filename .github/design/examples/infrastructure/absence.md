# Can the original computer stay off?

[Design](../../README.md) / [Infrastructure example](README.md) / [Distributions](distributions.md)

The team turns off the computer. A client can still use `notes`. Which
future actions has the team actually delegated?

Assume that the surviving target holds the currently accepted release
request and the running service has valid access to its database.
Routine upgrades pull from a private repository and need a new private
image. Renewal uses a DNS challenge. The name and certificate stay valid
through the upgrade test.

```text
     Retained release request -------> repair the present workload
     Source access ------------------> discover a new desired release
     New release + registry access --> obtain and run the new image
     Challenge access ---------------> renew the serving certificate
```

## Compare what survives

Cold checks below start after restarting the agents, losing their process
state and expiring their previous sessions. The target's own durable
objects remain. Assume the existing publisher can start from an already
verified image. “Read now” uses the existing running service. Test the
other columns independently after restart.

| What survives without the computer | Read now | Pull after restart | Install a new image from an edit | Renew existing name |
|---|---|---|---|---|
| Only a running publisher session | Yes | No | No | No |
| Independent source access | Yes | Yes | No | No |
| Source and registry access | Yes | Yes | Yes | No |
| Only challenge access | Yes | No | No | Yes |
| All three independent access paths | Yes | Yes | Yes | Yes |

For this example the release owner, issuer, workload identity, API,
data and observation paths otherwise work. The last column needs no new
source edit. Installing a new application image requires a fresh source
pull and independent registry access. A cached copy of that application
image would invalidate the test.

## What breaks the apparent independence?

The registry token might come from an external service whose own
certificate can be renewed only by the disconnected computer. The
publisher's workload may need to pull its own private image before
it can obtain the credential to reach the registry. Follow each
dependency through its next restart, expiry and replacement.

Try [restarting the only publisher](first-pull.md) with different
combinations of surviving access and cached content.

A team can accept that adding a new physical machine requires a person
while expecting routine application changes to continue unattended.
Record that limit at the corresponding effect. There is no single
property of the worker's location that establishes autonomy.

Try the same exercise for [loss of the target itself](rebuild.md).
That removes additional facts and changes which promises can be kept.
