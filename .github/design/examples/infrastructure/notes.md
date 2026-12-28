# One commit, from a chart to a saved note

[Design](../../README.md) / [Infrastructure example](README.md) / [Applications](applications.md)

Use the [team's selected release](../team.md#use-identical-inputs).
Suppose the `notes` chart accepts a
database endpoint, a reference to a Secret and an HTTP route. Its authors
know only their own application. The operator's workstation is switched off.

## What the authorized change contains

| Selection | Example value |
|---|---|
| Target and scope | The approved destination for the team, namespace `notes` |
| Release | `notes` version `1.4.0` with independently verified artifact identity |
| Database | Existing logical database `team-notes` with a tested recovery point |
| Credential | Approved version `notes-db-3` for exactly that application and database |
| Native input | Secret `notes-db`, entry `password` |
| Public endpoint | `notes.example.test` using the team's route and certificate policy |

These are concrete values for a design test. An editor or the author
can express them using the native declarations of the selected tools.
The release has no rule specific to the name `notes`.

## What must already be possible

The destination can pull the accepted revision and authenticate its
source. It has a place to run a workload, an approved release owner, a
way to obtain this credential version, and access to the intended
database. The route and zone owners accept requests in the team's scope.
These conditions can themselves be maintained by other agents.

```text
  Git revision r41
       |
       +-- release requirements ---> desired workload ---+
       |                                                 |
       +-- secret binding ---------> notes-db.password --+--> notes
       |                                                 |       |
       +-- database selection -----> team-notes ---------+       |
       |                                                         v
       +-- public name ------------> route and certificate --> client
```

## Observe a difficult ordering

1. The release owner observes the chart first. The credential is unavailable.
   It can establish the workload's specification without inventing a password.
   The service cannot yet claim database readiness.
2. The credential owner publishes the selected version. The process starts
   and verifies the intended database. A new endpoint becomes observable.
3. The route owner observes an address. The DNS writer loses the reply to
   its change. A fresh read finds the intended record, so it leaves it alone.
4. The client resolves the name, authenticates the endpoint and reads
   the [preexisting note](../team.md#use-identical-inputs) `N-1000`.
   It saves a new test note and reads it back. A fresh pass makes no changes.

Try an empty database with exactly the same connection details. A new
write and read can both succeed. The missing earlier note exposes the
wrong data. A copied test record could also be present in several places,
so keep the independent [dataset binding](storage.md) check.

The same result must hold if the credential and route requirements arrive
before the release. A failure at step three cannot restart the database or
rotate the password.

## Try changing just one input

- Remove a running instance. Its native owner should restore capacity from
  existing intent without a new Git revision.
- Change the chart without changing the credential. The release owner
  verifies the new artifact. The secret owner writes nothing.
- Remove access to the database. Healthy processes alone cannot establish
  a usable service. Report the failing interaction without initializing
  an empty database.
- Withdraw the route only. Stop advertising it under the [withdrawal
  rules](withdrawal.md). Preserve the application and its data.

A one-commit installation succeeds when the user can use the service.
The human did not order the components or approve each internal write.
Now [lose the installation](rebuild.md) and check which notes survive.
