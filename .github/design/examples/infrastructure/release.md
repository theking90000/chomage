# Who maintains a release?

[Design](../../README.md) / [Infrastructure example](README.md) / [Applications](applications.md)

A release declaration can already have an excellent owner. For example,
a compatible Flux installation could maintain a Helm release, while
Kubernetes controllers maintain the workload instances. Start by observing
what those owners actually guarantee in the chosen installation.

```text
  Accepted source ----> native release request
                                  |
                            release owner
                                  |
                 +----------------+----------------+
                 v                                 v
            workload spec                    service spec
                 |                                 |
          workload controller                 endpoint owner
                 |                                 |
          running instances -----------------> serving addresses
```

## Partition the effects

| Owner | Maintains | Leaves to another owner |
|---|---|---|
| Source publisher | The selected release request and inputs it owns | The generated workload and release status |
| Release owner | Intended application objects for that release | The runtime instances behind a workload |
| Workload owner | The requested running instances | The operator's selected release |
| Service consumer | Its own use of the service and evidence of the promised behavior | Repairs to the deployment |

Check field boundaries. If an autoscaler owns the active replica count,
a release update must preserve that assignment. If two tools continually
restore different replica counts, increasing the interval merely hides
the conflict.

Even one writer can request [ever more workers](../../composition/capacity.md)
when the capacity provider has already reached its limit. Check requested
and actual capacity separately.

## How to qualify an existing owner

1. Reconcile an ordinary installation with no Chomage-specific image,
   chart convention or API call from the application.
2. Interrupt a release after some objects exist. Verify what the native
   owner observes and whether the same request can resume safely.
3. Edit a managed field, then a field owned by someone else. The first
   must be repaired and the second preserved.
4. Keep a required credential unavailable. Distinguish a release request
   being accepted from a process becoming usable. Other releases progress.
5. Inspect uninstall behavior including hooks, cascading deletion,
   shared definitions, storage and data. Classify irreversible effects
   before granting that authority.

If a selected owner cannot meet a condition, isolate the missing effect.
Change its configuration, narrow its scope or replace it. A second release
loop writing the same objects makes the original evidence ambiguous.

## Which outcomes can a chart promise?

Many charts expose the necessary contracts through ordinary values and
native resources. Some contain imperative hooks with irreversible effects.
Treat the hook's external write as an effect with its own owner and
recovery test. When a repeated invocation might corrupt data and its
result cannot be observed, block unattended use of that path.

The [notes scenario](notes.md) exercises the result from a client's point
of view. [Updates](updates.md) adds the case where the running release
and the selected revision legitimately differ.
