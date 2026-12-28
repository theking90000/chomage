# A routine release while the computer is off

[Design](../../README.md) / [Existing tools](README.md)

Use the [team's selected release](../team.md#use-identical-inputs).
The selected tools have native declarations for a chart, a database
binding and a route. The team can author them directly. A dashboard may
prepare the identical edit.

```text
    Approved source revision r41
       |
       +--> release request -----> release owner ----> workload
       |                                                 |
       +--> credential binding --> secret owner -------->+
       |                                                 |
       +--> database selection --> data owner ---------->+
       |                                                 |
       +--> route request -------> exposure owners <-----+
                                             serving endpoint
```

## One change, several independent observations

The source publisher maintains the accepted requests in the target.
It preserves the fields owned by the native controllers. Each controller
can begin with an incomplete view of the others.

If the workload is created first, it may wait for `notes-db.password`.
The secret owner has to discover the binding without depending on the
workload becoming ready. Verify the actual database before directing
clients to the service. An independent client can now check that the
expected release reads and writes `team-notes`.
Read the preexisting `N-1000` before testing a new write. An empty
substitute can accept new notes while losing all earlier data.

One source revision does not make these writes simultaneous. Suppose a
release needs a new, incompatible database password. Prefer a distinct
native reference per version and permit overlap when the provider
supports it. Otherwise a changing name may point an old workload at an
incompatible value. If neither safe overlap nor an agreed interruption
is available, leave that change pending.

## Try a dashboard edit

A DNS application needs an existing provider token. A trusted editor can
seal it in an existing encrypted declaration accepted by a selected tool.
Protect recipient selection, purpose and destination independently of the
ordinary Git writer. Commit only the sealed declaration. The native owner
must be able to supply the selected token exclusively to the intended
workload and support independent recovery.

A tool able to decrypt every sealed value for arbitrary object destinations
would require a stronger trust boundary than this proposal allows. Test
whether a writer could name another recipient, change the workload image,
mount another application's secret or direct a privileged controller
through a seemingly harmless edit.

**Where to stop.** A chart that installs a cluster-wide controller can
change what every other installation can do. Admit the effects within a
previously agreed scope. Isolate any excess request and name which owner
can evaluate it. A general-purpose chart installer with unlimited rights
would fail [the team's test](../team.md).
