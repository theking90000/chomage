# An approved commit introduces an unfamiliar API

[Design](../../README.md) / [Infrastructure example](README.md) / [Applications](applications.md)

Use the [report controller](extensions.md). An authorized writer submits
the controller, its definition, an access request and a weekly report in
one change. The target has never served this kind. The original computer
is offline.

Assume the team already permits this publisher to request new APIs in
an independently assigned group. The controller's verified workload may
read reports in the assigned scope and exactly one approved input. The
request cannot change those limits.

```text
  Approved change
        |
        +-- desired definition ---> definition owner --> served kind
        |                                                      |
        +-- weekly report ------------------------------------>+
        |                                                      |
        +-- release --> verifier -> workload assignment        |
        |                                    |                 |
        +-- requested rights --------------->+                 |
                                             v                 v
                                      limited access    report request
                                             |                 |
                                             +-----> worker <--+
                                                       |
                                                report artifact
```

## Try a bad order

The publisher observes the report first. Its definition is missing. It
keeps the input pending while the independently readable declaration
of the definition and the release can progress. A publisher that rejects
the entire repository until all kinds are available prevents this
arrangement from starting.

The controller may be placed before it can read its inputs. Establish its
assignment from protected release evidence without waiting for the
controller to report success. The access owner can evaluate the finite
request. The target enforces the resulting scope. Verify both a permitted
read and a neighboring operation that must remain unavailable.

Try [the first report under different admission rules](first-report.md).
One change to the verifier can make the assignment impossible to establish.

The definition owner establishes compatibility with live objects and
discoverability. The publisher can now publish the report. The controller
observes it and eventually produces the expected artifact. The reader
checks that artifact through the ordinary application interface.

## Where the proposal can fail

- If publishing the definition would change an existing unrelated API,
  the initial assignment is insufficient.
- If the admission decision requires evidence produced only by the new
  controller, the trust dependency has no independent starting point.
- If the chart also writes the same definition or rights, choose one
  owner before enabling either writer.
- If request, assignment and policy cannot be bound to the same workload
  and target, withhold the resulting right.

The ability to install an extension automatically depends on prior limits
that actually cover its effects. Handing every chart permanent authority
to change the whole target would answer a different question.
