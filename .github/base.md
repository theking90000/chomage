# How small can Chomage Base be?

**Working hypothesis.** Independently published reconcilers can share a
resource contract and a reconciliation contract. The same reconciler could
run once on an external host for bootstrap or recovery, then continuously
on a long-lived host. WebAssembly (WASM) is the first candidate to explore
for running these reconcilers before Kubernetes exists. The runtime and
framework remain open.

## Boundaries

- **Base** concerns desired state, observations, authority and verified
  outcomes. It knows nothing of Git, repositories, commits, branches or
  revisions. How intent is stored and delivered stays entirely outside its
  contracts. Base assumes no Kubernetes, domain model or particular
  authorization scheme such as relationship-based access control.
- **A trusted seed** supplies the first executable code and trust anchors
  independently of the system being brought up. The CLI is a client.
  Trust must be established independently of it. Master credentials stay
  off the cluster.
- **A distribution** chooses which reconcilers and supporting tools to
  offer. Inclusion alone grants no authority.

## What a run must establish

Validate the desired state and observe the target. An unknown result cannot
establish absence. If evidence is missing, report what is unknown and withhold
the affected change. Compare intent with observations. At convergence a run
makes no writes.

The host must enforce separate capabilities to observe, act and delegate.
Permission to act never implies permission to pass that authority on.

Before acting, recheck the target, ownership, authorization and any conditions
that justified the difference. Apply only authorized differences, including
removal of owned state when valid intent calls for it. Observe the result
again and report what was verified. After interruption or an uncertain
outcome, a fresh run must be able to observe and compare again before retrying.

## Questions to resolve together

- What is the least information a resource must carry for a different host
  to resume reconciliation safely?
- Can a WASM host enforce separate capabilities to observe, act and delegate
  without giving a reconciler ambient access to the host?
- Would a signed approval limited to a specific effect and time window be
  sufficient? How should a host handle changed evidence or a repeated request?
