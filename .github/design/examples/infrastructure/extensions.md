# An application can introduce another agent

[Design](../../README.md) / [Infrastructure example](README.md) / [Applications](applications.md)

A team installs an existing controller that maintains reports. The same
commit contains a request for a weekly report. The controller does not
know Chomage exists. It exposes a public API, owns report production and
publishes evidence of the latest successful report.

```text
  Accepted source
      |
      +--- release request -----------------> Report controller
      |                                         ^    |    |
      +--- schema -------> API serves kind      |    |    |
      |                          |              |    |    |
      +--- declaration --------> Report --spec--+    |    |
                                   ^                 |    |
                                   +---- status -----+    | maintains
                                                          v
                                                   Report artifact
```

The controller reads the request through the public API, maintains the
artifact and observes it before updating the report's status. The release
owner can be healthy while report production remains blocked.

Try [the first installation](new-api.md) when the definition, access
request and report arrive together.

## Which part grows?

The installation gains another feedback loop. An existing deployment
controller may already maintain the new agent's process and access to
its inputs. A Chomage process does not have to discover an executable,
load a plugin or import the controller's implementation.

A different composition might maintain a child directly. In either
case the parent can report that it established the intended environment.
That fact alone cannot establish that the child's external effects
converged.

## What must be independent?

- A publisher can discover the release and schema requirement even
  while the new kind is missing.
- The [definition owner](definitions.md) can establish a compatible API
  without waiting for the first report instance.
- The access owner can establish the [specific rights](access.md) for a
  verified workload assignment. An untrusted chart cannot assign itself
  an API group, a more privileged identity or its own approver.
- The controller can operate from the public declarations and protected
  observations available in its environment.

An approved origin can reduce repeated manual review inside established
limits. A release replacing the controller's identity or expanding its
scope must qualify again.

## Withdraw the extension

A report may have an independent retention requirement. Discover existing
requests, consumers and outputs before removing the only owner capable
of cleanup. A missing controller can leave apparently valid old status.
Bind evidence to the current inputs and required lifetime. Keep shared
definitions while other owners depend on them.

The same reasoning applies to a release of Chomage itself. Its name
grants neither lifecycle privileges nor authority over other releases.

Try [two releases depending on the same extension](shared-api.md) and
remove the first one.
