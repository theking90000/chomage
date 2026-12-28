# Engineering workflow

This guide complements [Working on Chomage](../AGENT.md). It describes how
to turn an agreed design into a small, reviewable change. The project
contracts define the system; this guide defines the work process.

When exploring a new design, start with [composition](design/README.md).
An earlier proposal, existing implementation or worked example can be
removed from the design exercise. When implementing an agreed contract,
check for [changes to what others must supply or can rely on](design/examples/infrastructure/drift.md).

## Start with the requested outcome

Identify the current task before reading or modifying code. Distinguish:

| Task | Expected output |
| --- | --- |
| Explain or investigate | An answer grounded in the relevant evidence. Read-only unless a change is requested. |
| Explore a design | Alternatives, trade-offs, ownership and invariants. No implementation or invented decision. |
| Implement an agreed design | The selected subsystem and its declared public contracts. |
| Fix a defect | The smallest change that restores the expected behavior. |
| Edit documentation | The requested text or structure, preserving the intended meaning. |
| Review | Findings against the original requirements and the observable result. No unsolicited fixes. |

A broad project goal is not permission to implement all future phases in
the current task. Work on the current prerequisite first. If the task
requires another decision, explain the decision and its consequence before
making it. Resolve routine local implementation choices independently.

For an ordinary change, the outcome, existing contract, scope and relevant
verification should be clear from the request and a small set of files.
Do not create a planning document or a new framework just to perform this
check. When the contract is already settled, implement it directly.

## Preserve the original contract

Before implementing a subsystem, establish four things from the agreed
model:

- Which desired conditions and effects the subsystem owns.
- The information it can observe and the authority under which it acts.
- Its public inputs and outputs, including dependencies on other owners.
- How a fresh pass determines convergence, missing evidence and withdrawal.

A detailed implementation guide is not an independent source of truth.
Compare the guide with the agreed design before relying on it. If the guide
introduces a new assumption, identify which requirement necessitates it.
Do not silently promote an implementation convenience into a domain rule.

For example, consider a reconciler whose contract supplies one execution
environment containing its resource API configuration. A typed client and
a dynamic client created from that same configuration are implementation
details. Requiring a second independently authenticated environment is a
change to the contract. The latter must not be justified by tests written
against a new constructor that already assumes it.

Use the existing public contract for cross-subsystem interactions. If a
required contract is absent, apply the rule in AGENT.md: leave
`// TODO: not designed` at the point of use and describe the missing
interaction. In an intentionally incomplete subsystem implementation,
compilation may remain blocked. In a task intended to produce a usable
release, report the missing contract as a release blocker. Never invent a
provider, alternate resource, callback or fallback to hide it.

## Keep the design and implementation proportional

Reuse a mechanism that already expresses the required behavior. A new
persistent state, identity, registry, queue, cache, API or dependency needs
a concrete domain requirement. Convenience for a test, a hypothetical
future consumer, or making a partial implementation compile is not enough.

Examples:

- A resource already expresses an ownership relationship. Read that
  relationship instead of maintaining a second mapping that must stay in
  sync with it.
- Two reconcilers need to exchange an observation. Publish and consume the
  declared resource rather than calling a sibling or passing a snapshot
  through a parent. Do not prescribe an invocation order to make it work.
- A consumer needs confidential material from Credentials. Use the existing
  credential contract. Do not define a second credential store inside the
  consumer when assignment has not been designed.
- A single configuration value changes. Modify that value, rather than
  redesigning the configuration loader or adjacent behavior.

An implementation should remain understandable from the public contract.
Code size alone is not a quality measure: a few lines can violate an
ownership boundary, and necessary domain logic may require substantial
code. Prefer the simplest implementation that preserves the required
behavior, failure semantics and real operational constraints.

## Verify properties, not activity

Choose verification by asking what plausible failure it can expose. A
check is useful when its result would change confidence in the requested
outcome. Do not use the number of tests, simulated cases, tool calls or
successful builds as a proxy for engineering quality.

| Change or risk | Useful verification |
| --- | --- |
| Text-only edit | Read the changed text and check its meaning and references. No software build. |
| Local deterministic correction | Inspect the changed logic; exercise a targeted failing case if that provides new evidence. |
| Reconciliation convergence | Observe the relevant condition before and after the write; verify a fresh converged pass performs no write. |
| Interrupted write | Reobserve actual state before deciding whether another write is required. |
| Inventory temporarily empty | Confirm that insufficient evidence does not authorize withdrawal. |
| Parallel access or authorization | Exercise the actual concurrency or authority boundary, including the case that must fail. |
| Performance question | Measure the requested workload and metric in a representative setup. Keep expensive benchmarks separate from routine checks. |

A successful test may still verify the wrong property. For example, a test
that loads a complete resource list cannot establish how the reconciler
handles an unavailable inventory. A test running one worker cannot
establish that concurrent requests avoid a race. A successful build cannot
establish that an independent module respects its ownership boundary.

When asked not to run checks, respect that decision and state what remains
unverified. Writing a test and executing a test are separate tasks. When a
live environment test is required, use the authorized representative target;
do not start substitute infrastructure without a concrete reason. Do not
perform destructive or externally visible operations merely to validate
an unrelated change.

## Review against the original design

Perform a short scope and contract review before marking work complete.
For a substantial implementation, first review the proposed design against
the original requirements, then review the implementation against that
validated design. A review restricted to the implementation's own guide
can approve an assumption that was never part of the task.

Check the actual change, especially:

- Public definitions, constructors, dependencies, environment requirements
  and ownership of data and writes.
- New behavior, configuration defaults or effects outside the requested
  subsystem; preserve existing behavior unless changing it is necessary
  and within scope.
- Whether an unknown or missing observation is treated as evidence of
  success, absence or permission to write.
- Whether verification exercises the stated requirement rather than a
  substitute introduced solely by the implementation.

For a small fix these checks should be correspondingly small. If the same
symptom persists, use the exact failing observation to revise the diagnosis
rather than applying a series of speculative changes.

## Deliver the requested result

Keep work on the requested branch and preserve unrelated working changes.
Stage only the files belonging to the current task. Follow the repository's
working agreements for commits and pull requests. A read-only assessment
must not modify the repository, and an implementation task does not itself
authorize deployment, destructive operations or publication of a release.

Report the actual outcome: what changed, where it is committed or pending,
which relevant checks were performed, and any unresolved dependency or
unverified behavior. Distinguish implementation, compilation, tests and
verification on the real target. Do not claim convergence from a successful
write alone.

Use synthetic identifiers and examples in public artifacts. Include only
information needed to explain the technical change. Keep credentials,
personal information, private correspondence and unrelated local details
out of source files, commits, issues and pull requests.
