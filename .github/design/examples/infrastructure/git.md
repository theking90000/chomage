# From an edit to a condition an agent can use

[Design](../../README.md) / [Infrastructure example](README.md) / Versioned intent

A person, a dashboard and a release bot can all propose changes to one
private repository. Where the edit originates has no bearing on where
desired state lives. For a Git-managed scope, every lasting change to
intent goes through the accepted history of that scope.

```text
 Person ------+
 Dashboard ---+--- propose ---> Authorized publication ---> Private Git
 Automation --+                        |                        |
                                       | accepted revision      | pull
                                       v                        v
                                  Editor view             Git publisher
                                       ^                        |
                                       | observed outcome       | declares
                                       +------- Resources <-----+
                                                 |     ^
                                           reads |     | reports
                                                 v     |
                                              Effect owner
```

Here the effect owner can publish observations. Show the accepted
revision and, where evidence permits, the revision for which an
[outcome was verified](diagnosis.md). They can differ. The editor can
also read the evidence from an existing provider when that provider
already owns the observation and the editor has the necessary access.

## Who owns each change?

| Actor | Owns | Evidence of completion |
|---|---|---|
| Author | Proposed change to a particular starting revision | Exact reviewed difference and target scope |
| Authorized Git writer | Publication of that change under the repository's rules | The accepted history contains the intended change |
| Git publisher | The selected declarations in one destination scope | Read-back matches a complete, verified source revision |
| Effect owner | The corresponding change in the real world | Independent observation of the actual target |
| Reader or dashboard | Presentation of the evidence available to it | The display distinguishes accepted, applied, verified and unknown |

A [Git writer](authoring.md) can itself be a composition. An editor can
validate one requested change and a separately entrusted publisher can
check the actual difference before committing. A signer may attest to a revision.
A signature alone says nothing about whether the signer could change a
specific target or whether that revision is still current.

## Concurrent edits

The publisher checks the proposed change against the intended base. If a
second editor has moved the branch, compare again. Repeating an earlier
approval against a different effective change requires new evidence. If
a push reply is lost, inspect the accepted history before submitting
another change. A commit can exist on a different branch without being
accepted for this scope.

An update bot follows the same rules as an editor. A writer authorized
to adjust a chart version cannot also change the set of trusted sources,
the execution identity or its own publication limits.

## A dashboard can disappear

The DNS application already refers to credential `dns-provider-1`. Its
operator supplies the missing material through an authorized editor. The
editor commits an encrypted declaration. If the dashboard stops immediately,
the Git publisher can still discover that declaration and the DNS agent
can still verify access. The response to the browser is incidental to
convergence.

Keep automated observations in their owning systems. A dashboard can
read status while publishing edits to Git. Copying observed drift back
into the same desired fields would turn an accidental change into intent.

## Publishing safely

A repository may contain inputs for several destinations. Each publisher
uses an independently selected repository identity, accepted history,
path set and destination. Treat a surprising reset, an incomplete fetch
or an unverified source as loss of evidence. A deliberate rollback can be
published as a new authorized change.

See [checkout and publication](checkout.md), [partial publication](publication.md),
[Resources](resources.md) and [withdrawal](withdrawal.md).
Then [change the repository host](git-host.md) and test
[which participants need to move](move-source.md).
