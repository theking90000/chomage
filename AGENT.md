# Working on Chomage

Operators should find it easy to manage their infrastructure as a whole.
Maintainers should find it easy to understand and change one subsystem at
a time. Give both goals equal weight in every design decision.

See [Engineering workflow](.github/engineering-workflow.md) for task scope,
proportionate verification and review against the agreed design.
Start design work with [composition](.github/design/README.md). In an
architectural review, assume every previous design choice and every line
of code could be wrong. Derive what is needed from the outcome and test
the case for removing each part. When implementing an agreed contract,
preserve it until a change has been agreed.

## Philosophy

Start with what a person or another system should be able to rely on.
Draw how independent participants could produce that behavior together.
When one supplies something another needs, explain the interaction, who
owns each effect and what remains to be supplied from outside. Draw the
whole as one participant and try using it in a different composition.

No list of components, concepts or steps is a prerequisite for this
exercise. Try removing even the proposed agents. A solution that already
works needs no new machinery.

### For operators

An operator should be able to start with a personal computer and existing
machines, describe the infrastructure and applications they want, and
delegate work progressively. Reconciliation should continue with the
workstation offline. When human intervention is necessary, make clear
what is missing or needs approval.

If the infrastructure is lost, operators should be able to rebuild from
independently preserved material and recover their application data.

### For developers and maintainers

Think of Chomage as a **multi-agent system of autonomous reconcilers**.
Each agent observes its environment, decides what to do within its authority
and verifies the effects it owns. A composition of agents can itself act as
one agent under the same contract. Keep each subsystem understandable in
isolation at every scale.

Reason from first principles in design discussions, diagrams and code.
Start from one desired outcome and identify who declares it. For each
agent, describe the condition it maintains, what it can observe and what
it can change. Explain how the outcome emerges from those local rules and
explicit interactions. Distinguish the execution tree from the flow of
intent and observations between agents.

Connect only the participants that need to interact. Identify what
crosses each boundary and which decision depends on it. If two agents
depend on the same limited supply, account for that condition without
inventing a direct dependency between them.

Treat reconciliation as a feedback loop. Trace how a change made by one
agent affects the others through their public contracts. Can the loops
converge together? Can they undo each other's work or wait forever for
one another? What can still progress if a peer disappears? How does a
fresh run verify the outcome when that peer returns? Make the cause of
a stalled loop observable.

Compose existing tools so there is as little Chomage-specific code as
possible to maintain. Code should express the properties of the architecture
directly. Before adding a mechanism, ask whether the desired behavior
already follows from the existing contracts.

### Access constraints for every agent

- Supply access explicitly. Execution location and position in the agent
  tree alone grant no access.
- Let each agent run with independently supplied credentials.
- Never assume administrative privileges, escalate silently or fall back
  to more powerful credentials.
- Report missing permissions with the affected operation and target.
  Keep credentials out of diagnostics.

### Challenge every architectural exception

**Default to no exceptions.**
Treat a proposed special case as a design defect until its necessity
is demonstrated. First reconsider the ownership boundary and try to
express the behavior through ordinary reconciliation and composition.
Keep domain-specific rules inside the subsystem that owns them.

Never turn a familiar deployment example into an architectural rule.
Execution location alone determines neither purpose nor authority.
Recovery is an outcome of reconciliation that a suitably equipped
distribution can achieve.

Before introducing an exception, name the required property, show a
concrete case where the common contract cannot provide it, and explain
why changing the decomposition would still fail. Discuss the trade-off
with the user before adopting the exception. Implementation convenience
alone is insufficient.

### A concrete operator goal

In one possible arrangement, a private Git repository on any Git host
holds the desired state of the entire installation. Use the same
declarative model for machine enrollment, networking and the application
lifecycle. An authorized commit should ordinarily be enough to deploy
or update an application that knows nothing about Chomage. Test rebuilding
from a trusted checkout, independent recovery material and application
backups.

Git and Resources are ordinary reconcilers in this
[composition](.github/design/README.md#compose-recursively). GitOps
emerges when agents automatically pull versioned declarations from Git
and continuously reconcile them. Consider which participants the
operator actually needs.

## Working with the current implementation

Apply the following agreements when implementing against the existing
contracts. A design exercise can question any of these choices. It does
not by itself change the contract an implementation must follow.

### Reconcile every managed condition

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

### Work inside one subsystem

Treat every system as a subsystem of a larger one. Before writing code,
take as much time as needed to identify what the selected subsystem owns,
what it needs from others and where its responsibility ends. Repeat this
review whenever a dependency appears. Reason from the subsystem's public
contracts. Leave the design of the enclosing system and its peers alone.

Implement only what belongs inside the selected subsystem. For every
interaction that crosses its boundary, follow one of these two rules.

- If the public contract exists, use it directly. In most modules this
  means reading or writing resources through the Resources API.
- If a required contract has yet to be designed, write `// TODO: not designed`
  at the point of use and describe the missing interaction. Leave the
  dependency unresolved so the affected code fails to compile. Never
  invent a resource format, interface, adapter, callback, stub or fallback
  to make it build.

If the code compiles despite a missing required contract, treat that as a
failure. Revisit the boundary and remove whatever concealed the dependency.
Report which interaction is missing and why it prevents compilation. Leave
the design of any new subsystem for a separate, explicit task.

### Keep modules independent

Use the [Base contract](base/base.go) wherever reconciliation occurs. Each
reconciler chooses its scope and obtains its own intent and observations.
Keep Git, Kubernetes, resource formats, execution technology, scheduling
and authorization policy outside Base.

Each reconciler must be able to run from its declared environment alone.
Build clients from that environment and use its authenticated identity to
act. Implement observation and authority checks inside the module. Never
require callers to inject clients, snapshots or callbacks to complete a pass.

Before adding a dependency, ask “Which subsystem owns this decision?
Am I using its public contract or creating a second way around it?”
When callers must reconstruct a module’s observations or apply its rules,
they depend on its internals. A rule change can then leave callers making
inconsistent decisions. Exchange requests, evidence and results through
the established public contract. Most modules use Resources. Reconcilers
that share a Resources API exchange domain data exclusively through it.

Modules own their domain logic and public definitions. Compose through
public contracts and observable conditions. Never depend on another
reconciler's internals, invocation order or execution history. Continue
independent work when a dependency is unavailable.

Separate authority to observe, act and delegate. A notification prompts
another observation and grants no authority. The CLI is a client. Establish
initial trust independently of the system being reconciled.

### Compose reconcilers recursively

A distribution selects the initial reconcilers, their arrangement and the
conditions they need to start. It can be as small as a shell invocation
running two independent reconcilers. Resources, Applications and Git are
all optional. Keep domain workflows out of the distribution.

A parent can itself implement `base.Reconciler` and reconcile a whole
subtree. Its caller uses the same contract as for a leaf. No separate
distribution interface is needed. Children can be linked into the same
executable or supplied as independent executables unknown at compile time.
The initial tree can grow through reconciliation. For example, Applications
can derive its children from Application declarations.

Let each parent establish and maintain the environment it provides to its
children. It owns the lifetime of the processes and services it starts,
including cleanup when a child is withdrawn or the parent stops. Tree
position alone grants no authority and provides no security isolation.

Keep the runner responsible for driving rounds and the native runtime
responsible for executing subprocesses. Neither needs to know which
packages are present or how to interpret their configuration.

The pass's `context.Context` is its environment. Each subsystem owns its
private context keys and typed accessors. Keep Base free of context keys,
environment wrappers and registries. Derive a context from the caller's
context to preserve cancellation, deadlines and unrelated values.

Forwarding a context forwards its access. Start with a context appropriate
for all children and add narrower grants only on the receiving child's
branch. For example, `credentials.WithIdentities(ctx, identities...)`
supplies the age identities used by `credentials.Resolve(ctx, ref)`.
Calling `credentials.WithIdentities(ctx)` removes inherited identities.
Keep domain declarations and observations in Resources.

Keep native runtime imports in executable entry points. Only the subprocess
boundary requires serialization. Select the child's JSON request explicitly
with `native.WithRequest`. The runtime sends one line per pass over stdin,
defaulting to JSON null. Never serialize the whole context. Use `native.Serve`
to forward an opaque request or `native.ServeFunc` to decode it and supply
values through the owning subsystems' accessors.

Keep the environment in memory. Running a reconciler must leave no
runtime files or other incidental state on the host. Do not synchronize
through files, temporary directories or shared memory. Keep credentials
out of command arguments, logs and results.

### Reconcile in rounds

One pass invokes one reconciler. Use `compose.Group` for independent
children. Use `compose.Sequential` for prerequisites. A sequential pass
starts at the first child and stops at the first error or non-converged
state. Propagate
`Pending` up the tree so the outermost runner repeats the **whole round**,
including siblings that previously reported `Converged`. Never loop inside
a subtree waiting for a sibling to establish a prerequisite. Preserve
errors and unresolved conditions in the report.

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

### Resources design

Supply exactly one `base.Reconciler` with `server.WithChild(ctx, child)`. Use a
Compose group as that child to share the API. One distribution might
select Filesystem and Applications, another Git and Applications, and a
third Filesystem and Machine. The same Resources implementation must work
with all three without knowing those children by name. Two Resources
parents in one tree can maintain independent inventories.

For local runs, Resources maintains an authenticated in-memory API server
and supplies its child with `resources.WithKubeconfig(ctx, config)`.
Only the executable entry point decodes the trusted child
command. Reuse its process across passes and keep the command fixed.
The server can live across passes. Its inventory and status can disappear
on exit. Use the Kubernetes API and CRD format so the same clients can
work against an established Kubernetes API. Support only the features
we need.

Distinguish initial access from discovery. A child needs a way to reach
the API before it can read any resource. Once connected, independent
reconcilers discover and exchange domain information exclusively through
resources. Do not add a parallel registry or use reconciliation results
to relay credentials or domain data.

For example, the Machine reconciler maintains its own ResourceDefinition.
The YAML reconciler publishes declarations it can validate and reports
missing definitions. Publishing either a definition or a declaration
requests another round. If Machine ran before YAML, it discovers the new
declaration on its next pass. Neither reconciler calls the other.

## Working agreements

Keep verification proportional to the scope and risk of the change. For
small, low-risk edits, reviewing the diff is enough. Create a temporary
repository or run an end-to-end test only when a specific risk warrants it.

Discuss design choices with the user before recording decisions. During
design exploration, wait for an explicit request before implementing a
component or choosing its directory layout. Keep internal design
notes in `.github`, including [Base design questions](.github/base.md).
The README, website and docs are preserved for a later rewrite. They do
not define the new design. Write in English.

Use short descriptive branch names without the `codex/` prefix. Open pull
requests ready for review, never as drafts.
