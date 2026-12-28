# Identify the software that will run

[Design](../../README.md) / [Infrastructure example](README.md) / [Applications](applications.md)

An operator approves an update of `notes` to version `1.4.0`. The selection
must remain meaningful when a registry is temporarily unavailable, a tag
moves or another publisher offers software under the same name.

```text
  Approved origin and scope           Requested release and values
              |                                    |
              +----------------+-------------------+
                               v
                  Identify the actual content
                               |
                               v
                 Check actual effects against limits
                               |
                      approved selection
                               v
                     Supply to installer
                               |
                     Verify running revision
```

## Four different observations

| Observation | Establishes | Still to check |
|---|---|---|
| A registry can be reached | The endpoint answers | Identity of the source and authority to publish there |
| An origin is approved | The source is eligible within its scope | The actual bytes selected and what the release requests |
| Content matches the approved immutable reference | The selected object is the expected one | Transitive dependencies, values and resulting effects |
| A release owner reports the intended revision | Its current view of the install | Running workload identity and behavior |

An artifact digest can identify content. It cannot grant permissions.
Where reproducibility matters, bind the selection to the chart, referenced
images and dependencies that can change behavior. A chart digest alone
may leave its image tags mutable. Treat substituted content as a different
decision even when the version label is unchanged.

## Keep the trust boundary small

A registry reader needs access to its selected artifacts. That account
has no reason to publish a release or change the approval of its own
origin. Installing a private chart and pulling its workload images may
involve different actors. Give each only the access it actually uses.

Before deploying a release, evaluate its effective write scope. Include
cluster-wide definitions, privileges, external hooks and the application
identities it could control. A review of chart defaults cannot authorize
arbitrary later values.

## Failure and replacement

- If the origin is temporarily unavailable, preserve the current release.
  Report whether the selection, fetch or verification failed.
- If the selected version now resolves to different content, stop that
  replacement. An existing healthy release can remain available.
- If a mirror supplies identical verified content, its use still requires
  an approved source and disclosure policy for any reader credentials.
- If a previously approved artifact can no longer be trusted, reassess
  continued use under the owner's containment policy. A failed fetch
  cannot establish revocation.

**Open.** For the first supported chart, show how the chosen release
owner proves the relationship between approved inputs, dependency
identities, applied objects and running software.
