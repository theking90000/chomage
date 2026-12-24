# Working on Chomage

Start from one desired outcome. Trace who declares it, who can observe and
change it, and how a fresh run can verify it after interruption.

## Reconcile every managed condition

Give each managed effect one authoritative reconciler. This includes the
prerequisites other reconcilers need, such as resource definitions. Use the
same comparison for initial setup, updates, drift, recovery and withdrawal.
Avoid installation hooks and special first-run sequences.

Validate intent and compare it with fresh observations. Before each write,
recheck identity, ownership, authority and the conditions that justify the
change. Verify the effect by observing again. At convergence, write nothing,
including unchanged status.

Assume execution can stop after any write. After a timeout, conflict or
interruption, observe again before retrying. A previous write may have
succeeded. Caches and open connections may speed up a pass. Correctness
must survive losing them. Keep irreplaceable inputs and ownership evidence
recoverable independently of the process.

Remove only effects whose ownership and withdrawal are established. Each
domain must define sufficient evidence. An empty inventory during startup
or a failed read cannot establish withdrawal. Require explicit approval for
destructive operations such as erasing a disk.

## Keep modules independent

Use the [Base contract](base/base.go) wherever reconciliation occurs. Each
reconciler chooses its scope and obtains its own intent and observations.
Keep Git, Kubernetes, resource formats, execution technology, scheduling
and authorization policy outside Base.

Modules own their domain logic and public definitions. Compose through
public contracts and observable conditions. Never depend on another
reconciler's internals, invocation order or execution history. Continue
independent work when a dependency is unavailable.

Separate authority to observe, act and delegate. A notification prompts
another observation and grants no authority. The CLI is a client. A
distribution selects initial implementations and supplies an entry point.
Keep domain workflows out of that composition. Establish initial trust
independently of the system being reconciled.

## Reconcile in rounds

One pass invokes one reconciler. One round gives every available reconciler
a pass, in any order. If any pass returns `Pending`, run another full round,
including reconcilers that previously reported `Converged`.

- Return `Pending` when you change a condition that could affect another
  pass, even if your own work is complete. Also return it when you can make
  more progress immediately. This takes precedence over blockers elsewhere
  in the same pass.
- When no immediate work remains, report `Blocked` for a known obstacle,
  `Unknown` for insufficient evidence or `Converged` for verified agreement
  with intent. Report execution failures and cancellation as errors.
- Stop when a full round produces no `Pending` results. Report outstanding
  blockers, uncertainty and failures. A quiet round can still leave work
  unresolved. Bound execution and never spin while waiting for an external
  event, a timer or approval.

## Resources design

Use the Kubernetes CRD format and support only the features we need.
Start with an in-memory provider for local runs. Its inventory and status
can disappear on exit. Keep the provider contract implementable by a
future Kubernetes integration. Reuse existing mechanisms where they fit.

For example, the Machine reconciler maintains its own ResourceDefinition.
The YAML reconciler publishes declarations it can validate and reports
missing definitions. Publishing either a definition or a declaration
requests another round. If Machine ran before YAML, it discovers the new
declaration on its next pass. Neither reconciler calls the other.

## Working agreements

Discuss design choices with the user before recording decisions. During
design exploration, wait for an explicit request before implementing a
component or choosing its directory layout. Keep internal design
notes in `.github`, including [Base design questions](.github/base.md).
The README, website and docs are preserved for a later rewrite. They do
not define the new design. Write in English.

Use short descriptive branch names without the `codex/` prefix. Open pull
requests ready for review, never as drafts.
