# Maintaining Chomage product documentation

Use this guide when adding a capability, changing behavior, correcting a page or
reviewing documentation. A reader should be able to decide whether Chomage fits
their infrastructure, express the desired state and understand the consequences
without consulting the source.

Start with the [change checklist](#plan-the-change). For a specific task, jump to
[page placement](#choose-a-home), [applications](#document-an-application),
[resource references](#document-a-resource), [examples](#write-examples-that-compose)
or [verification](#verify-the-change).

## Plan the change

1. State the reader's question in one sentence. For example, “Can DNS follow
   the public address of my home router?” Identify the decision the answer changes.
2. Establish what the reader already has. A fresh workstation, a local checkout
   and a cluster following a branch are different starting points.
3. Identify the public change. Check the versioned schema, CLI prompts, defaults,
   published artifacts, tests and actual behavior privately. Follow references to
   the applications that produce and consume the resource.
4. Find the canonical page and search for the old name, command, default,
   examples, inbound links and affected warnings. Check the README and website
   copy too. Treat existing documentation as evidence to examine.
5. Edit the smallest set of pages that tells the whole truth. Remove duplicate
   explanations, abandoned plans and stale procedures. Preserve useful project
   material in the appropriate internal document.
6. Verify the reader's decision, the examples and the paths into the page.
   Report what you could actually check and any unresolved discrepancy.

If the implementation and agreed contract disagree, describe the difference to
the maintainer. Avoid promising the intended behavior or silently redefining
the product. A documentation task does not authorize changing product behavior.

### Decisions already made

**Your stack, in sync.** Chomage manages infrastructure using Kubernetes and
continuous reconciliation. It serves home installations and production
environments. A single machine and a fleet are points on the same continuum.

Introduce the product at increasing depth on the same page. First explain
machines, networks, workloads and data. Then explain how Git describes them.
For experienced readers, show how Kubernetes resources and reconciliation
extend that model. When useful, explain the distribution as components selected
and configured to work together. Keep Go build targets, internal agent trees
and hypothetical alternative platforms out of the product description.

| Reader | What the page should make possible |
| --- | --- |
| New to self-hosting | Decide what equipment is suitable, what will change and what could be lost. Define unfamiliar terms where they affect the next decision. |
| Familiar with Docker Compose | Recognize editable YAML and understand the migration boundary. Make clear what happens to existing containers, disks and addresses. |
| Kubernetes operator | Jump to the exact API, declare the configuration directly in Git and reason about status, dependencies, upgrades and removal. |

Assume Kubernetes fluency in API references. Elsewhere, introduce a concept
through its use. A claim is an application's request for storage. A control
plane manages the cluster. Explain the role of Talos, WireGuard, Flux or age
when it first matters. Link to upstream documentation for deeper background.
Avoid parallel beginner and expert manuals.

### Decide when to ask

These decisions are the baseline for routine additions and edits. Look up facts
yourself. If a change would alter the audience, public positioning, safety
promise or interaction model, use `grill-me` and its `grilling` instructions
to clarify the open decisions before redesigning the material. Ask independent
questions together, recommend an answer to each and explore dependent choices
after the answers. Confirm the shared direction before implementing a new one.
Do not reopen settled decisions for a routine page update.

## Choose a home

| Reader's question | Canonical home | Keep elsewhere |
| --- | --- | --- |
| What is Chomage? | [Repository README](../README.md) for a concise introduction and links. [Product overview](../docs/README.md) for infrastructure, repository, applications and synchronization. | Contributor workflow and project milestones |
| What does using it feel like? | [Getting started](../docs/setup.md) for installation, a short interactive example and its observable result | Complete feature tour or compulsory sample workload |
| How do declarations fit together? | [How it works](../docs/packages.md) for names, references and desired versus observed state | Controller execution order |
| What can I manage? | [Machines](../docs/machines.md), [networking](../docs/networking.md), [storage](../docs/storage.md) and [credentials](../docs/credentials.md) | Exhaustive field tables |
| Where does a change take effect? | [Repository](../docs/init-example.md), [reconciliation](../docs/distributions.md) and [access](../docs/access.md) | Repeated publication instructions on every application page |
| Which capability supplies this resource? | [Applications](../docs/applications/README.md), then the owning application and its adjacent references | A second copy under the core APIs |
| What can I type or declare? | [CLI](../docs/commands.md) and [global resource index](../docs/resources/README.md) | A mandatory learning sequence |
| How is Chomage built or developed? | [Workstation builds](workstation-tools.md), [engineering workflow](engineering-workflow.md), [design](design/README.md) and [roadmap](roadmap.md) | Product navigation, search and sitemap |

Organize by what a reader manages. Preserve useful URLs even when the visible
page title changes. The paths in this table describe the current layout. Change
the tree when a more natural organization emerges. Keep one canonical answer
and give readers several ways to find it.

A configuration example normally belongs beside the feature it explains.
Use a diagram and connected declarations when multiple applications cooperate.
Reserve ordered procedures for operations where sequence matters, such as
restoring data, changing access or migrating a resource. A separate gallery
of full infrastructures is deferred. Avoid creating a general tutorials,
troubleshooting or FAQ section to hold material that already has an owner.

## Explain how changes take effect

Present Chomage as one product. Introduce the tools when the user needs them.

| Interface | Reader's mental model | Boundary to make explicit |
| --- | --- | --- |
| `chomage` | Prepare and review declarations | A local commit, remote publication and running configuration are distinct. Some prompts offer external actions. |
| `chomage-k8s` | Reconcile a selected commit from the workstation | Identify the revision, machine changes and approvals. A completed run does not keep watching the branch. |
| Operator and Flux | Continue work delegated to the cluster | Name the required declarations and access. Identify work that still requires the workstation. |

Introduce the distinction between an action and a declaration gently. For
example, adding a network member changes which peers the existing machines
should accept. Readers need to know why those peers can change without edits
to each machine's file. They need no lesson on imperative programming.

Separate these events whenever confusing them would change the outcome.

- A file is edited, committed, pushed or fetched.
- A declaration reaches the cluster and the required API is available.
- The resource reports readiness for the current configuration.
- The real-world result becomes visible, such as a DNS answer after caching.

Explain the reverse path too. A tracked resource can be pruned. Stopping sync,
removing a workstation declaration and uninstalling a Package have different
effects. State which data, provider records, bindings or credentials survive.
Never imply that reverting Git restores volume contents or revokes a copied key.

### Keep the first use short

Show how to obtain matching tools and check their availability. Verify published
release names and supported platforms before writing download commands. While
no binary is available, say so and link to project instructions. Keep the
compilation procedure in `.github/`.

Use a small `chomage init` example, selected prompts and the files or commit
the reader should see. Offer a safe stopping point before applying changes.
Explain `chomage-k8s` with the machine requirements and the disk warning before
any approval. Put each prerequisite where it becomes relevant.

Describe Git hosting through the integration. If authenticated `gh` can offer
repository creation, deploy-key registration, webhook setup or publication,
show the actual choice and its permissions. Avoid a compulsory GitHub account
or a manual GitHub tutorial. Give the corresponding SSH path where appropriate.
Distinguish personal push access, read-only sync and automation that can write.

## Document an application

Treat each application as independently installable. A reader may arrive from
search without having read the overview. Open with what the application
provides, when to choose it and the most important limit. Scale the depth to
the consequences. Metrics Server and Portable Storage warrant different lengths.

1. Identify what works independently, what requires another application and
   what is optional. State when the resource becomes usable. An installed CRD
   alone cannot supply the behavior after the application has been removed.
2. Show the supported CLI helper and what it declares. If a subsequent run
   configures resources, explain why the same command appears again.
3. Offer the minimal equivalent Package in a fenced block with the info string
   `yaml package`. The site collapses it and GitHub shows the YAML. Link to
   [the shared Package example](../docs/applications/README.md#declare-a-package-in-yaml)
   for Repository and digest selection. Keep the example readable on both surfaces.
4. Document supported `spec.values`, required settings, defaults and consequences.
   Separate install-time settings from ongoing configuration through resources.
   Omit an empty values section. Verify published defaults as well as chart values.
5. Demonstrate a realistic declaration and explain the resulting behavior.
   Connect to each resource reference and relevant integrations. For a dependency
   outage, tell the reader what waits, expires, stays usable or gets withdrawn.
6. Put risk beside the decision. Cover relevant trust boundaries, public exposure,
   data consistency, recovery limits, migration and removal. Leave common
   publication, upgrade and removal mechanics in the application overview.

Use Package for application installation. Keep direct Helm installation,
imperative manifest application and rollout checklists out of product pages.
Avoid `kubectl` commands, including routine verification after installation.
The access page explains how to obtain and protect a kubeconfig. Readers who
choose to use a Kubernetes client already know how to use it.

### A worked editorial example

For [DNS](../docs/applications/dns/README.md), start with a fixed A record in
an existing zone. Explain the provider credential and who can decrypt it. Show
a Domain and a DNSBinding that agree on the zone. Then explain how replacing
the record with an Edge reference changes the source of addresses.

This example teaches three decisions. A fixed address needs no Edge. A local
interface behind NAT can expose a private address. Deleting a binding can leave
published records at the provider. Keep the exact selector rules and ownership
conditions in the linked references.

## Document a resource

Maintain one canonical reference per kind. Keep closely coupled existing
references such as [Repository and Package](../docs/resources/packages.chomage.dev/package.md)
together when both contracts remain easy to find. Place application resources
beside their application, including an API whose group is shared with core
resources. Index every kind by API group and link it to its owner.

A Kubernetes operator should be able to author a valid declaration, predict a
change and interpret the outcome from the reference alone. For each kind check
the following against the served version and observable behavior.

| Area | Evidence the reference should contain |
| --- | --- |
| Identity | Exact `apiVersion`, kind, scope, naming limits, namespace rules, availability and owning application. Identify supported versions during transitions. |
| Minimal example | A valid document with consistent references and prerequisites. Mark fragments and required substitutions. For system-created resources show what creates them and how to interpret them. |
| Fields | Full paths, types, nested objects, list elements, map keys and values, requiredness, defaults, formats, units, enum values, ranges, patterns and size limits. |
| Combinations | Required children of an optional parent, mutual exclusion, exactly-one choices, conditional requirements, uniqueness and the difference between omission, empty values, zero and false where meaningful. |
| References | Target kind, scope, name resolution, cross-namespace permission, accepted credential format and effects of a missing or unavailable target. |
| Behavior | What changes on creation, which updates propagate, immutable fields, replacement, conflicts, retries, identity across recreation and deletion consequences. |
| Observations | Status fields, conditions, reasons, generation or freshness checks, stale observations and what readiness actually guarantees. Explain the decision each signal supports. |
| Ownership | Which values the user declares, which are reported, who can alter external state, what survives removal and what needs independent recovery. |

Use compact three-column tables when possible. Keep constraints close to the
field they qualify. Link the versioned schema for exact syntax. Explain the
supported subset of an upstream API, such as [HTTPRoute](../docs/applications/ingress/http-route.md),
including unsupported combinations and conflict handling. A schema link cannot
explain the meaning of omission or which behavior Chomage implements.

For example, the Backup schema permits omission of `source` because a driver
can supply `externalVolume`. “Optional PVC name” would mislead a reader.
Write “For a PVC backup, supply the claim name in `source`. Exactly one of
`source` and `externalVolume` is required.” Explain who executes each form.

For other public interfaces, apply the same precision. Document CLI defaults,
working directory, inputs, prompts, output, exit behavior and external effects.
For an HTTP API specify method, path, authentication and authorization boundary,
request, response, error handling and what a retry can repeat. Never infer a
stable public interface from the existence of an internal endpoint.

## Write examples that compose

- Use English and a precise, professional tone. Prefer concrete descriptions
  of behavior, present tense and short paragraphs. Technical terms belong
  where they improve precision. Avoid slogans in explanations, filler,
  invented terminology and promises about future releases.
- Use the same synthetic names across related declarations. Explain which
  resources already exist. Clearly distinguish a complete manifest, an excerpt
  under a named field and a status sample. A reader must know what to commit.
- Use documentation addresses and example domains. Mark values the reader
  must replace. Show where a digest, verified repository ID or credential
  comes from. Keep private keys, live tokens and real infrastructure out of
  examples. Warn before printing or exporting confidential material.
- Show a small working case before advanced options. Use the CLI to expose
  the resulting YAML when both paths exist. Explain shared behavior once.
  A direct YAML reader must be able to skip the wizard.
- Use illustrations for infrastructure, diagrams for relationships and
  tables for choices or contracts. Label the meaning of arrows. A diagram of
  resource references should not imply network traffic or startup ordering.
  Explain the conclusion in text so it survives a small screen or missing image.
- Reserve prominent warnings for irreversible actions, significant exposure
  or data loss. Place the warning before the choice. Document limitations
  proportionally to their effect on the user.

### Edit for decisions

| Weak wording | Prefer |
| --- | --- |
| “Chomage makes self-hosting effortless.” | “Chomage manages machines, networks and applications from a Git repository.” |
| “Run the helper, then check the controller rollout.” | “The first run declares the DNS Package. Run the helper again to connect a zone.” |
| “The reconciler caches endpoint observations.” | “A stale observation preserves previously published addresses. Removing a member explicitly can withdraw its address.” |
| “The volume moves automatically.” | “Recovery uses the last verified snapshot. Writes made after that snapshot can be lost.” |
| “Check the logs if the volume is Pending.” | “A claim can remain Pending until its first consumer is scheduled. A suitable machine needs a matching writable pool and sufficient capacity.” |

Use the troubleshooting skill to discover missing prerequisites and misleading
expectations. Put the explanation near the decision and the precise reason
in the reference. Keep generic debugging recipes out of the application page.
Retain ordered safety checks where proceeding too early could damage data.

## Use the repository skills

Look for `.agents/skills/<name>/SKILL.md` in the checkout. The
[repository skill snapshot](https://github.com/theking90000/chomage/tree/e299a203db41b6ce47c24fc5d5d81e31f91f4c80/.agents/skills)
is available separately if the branch lacks these files. Prefer current
repository guidance when available. To inspect that snapshot without changing
the working tree, run the following from the repository root with Git access
to the project.

```sh
git fetch origin documentation-skills
skills_dir=$(mktemp -d)
git archive e299a203db41b6ce47c24fc5d5d81e31f91f4c80:.agents/skills | tar -x -C "$skills_dir"
cat "$skills_dir/README.md"
```

Open the relevant skill instructions and their supporting references. Use the
tools for the question at hand. A broad rewrite calls for all eight perspectives.
A spelling correction needs a proportionate review. The audience and product
decisions in this guide apply even when a generic template assumes an SDK,
a mandatory tutorial, a Kubernetes expert or an imperative installation.

| Skill | When to use it | What to bring back to the edit |
| --- | --- | --- |
| `developer-docs-structure-audit` | New sections, moves or broad rewrites | Inventory pages and navigation, classify the reader need, find gaps, duplicates, broken paths and orphan pages. |
| `dx-audit` | Changes to first use, CLI, configuration or integration | Identify hidden prerequisites, unexpected side effects, unsafe defaults and unclear outcomes. |
| `docs-writing` | Drafts and revisions | Give each page a clear purpose, consistent terms and a useful first paragraph. |
| `developer-quickstart-guide` | First-use material | Verify the shortest safe path to an observable result from a clean starting state. |
| `developer-how-to-guide` | A real objective involving choices or ordered operations | Prefer the desired configuration and result. Keep necessary order, recovery and stop conditions. |
| `developer-troubleshooting-docs` | A likely or costly misunderstanding | Connect an observable symptom to a contract, prerequisite or safe correction. |
| `api-reference-quality` | CRD, CLI and HTTP reference changes | Compare the entire affected public surface with the documented fields, behavior and examples. |
| `cold-reader` | New journeys, substantial rewrites or risky explanations | Determine what an independent reader understands before seeing later material. |

## Publish through the website

Follow the [website instructions](../website/README.md) for tooling and tests.
Use one level-one title per Markdown file. Link to relative Markdown paths
and stable heading anchors that work on GitHub and on the exported site.

- Register new pages in [navigation](../website/src/lib/docs.ts). Application
  directories use `docs/applications/<app>/README.md` with sibling CRD pages
  and `application("<app>")`. Core reference paths use the exact API group.
- Update the global index, related feature pages, README and illustrated site
  copy wherever the changed behavior appears. Check search by task, display
  name and exact kind. Check that the sitemap contains the intended pages.
- Preserve working paths. When a public URL changes, update inbound links and
  [redirects](../website/public/_redirects). A move from `name.md` to
  `name/README.md` can preserve the site URL while breaking GitHub links.
  A redirect cannot repair a missing heading within a page.
- Adapt navigation, components and layout to improve usability. Preserve visual
  coherence and a readable Markdown fallback. Verify long field names, tables,
  diagrams, keyboard navigation and disclosures on narrow screens.

## Verify the change

Scale checks to the failure they can expose. Follow the
[engineering workflow](engineering-workflow.md) for scope and reporting.

| Change | Useful checks |
| --- | --- |
| Wording or links | Read the surrounding section, follow modified links and anchors, check the diff. Internal Markdown alone needs no site build. |
| First use or CLI | Use the matching tools in a disposable checkout with synthetic values. Compare actual prompts, commits, files, help and outputs. Stop before unauthorized live operations. |
| Resource or example | Parse YAML, including multi-document blocks. Compare field paths with the served schema, test required combinations and review policy and status semantics separately. Record any substituted placeholders. |
| Site or navigation | Run the relevant website checks and export. Exercise search, application-to-reference links, redirects on the appropriate host, mobile layouts and no-JavaScript reading. |
| Recovery or destructive operation | Verify identity, prerequisites, stop conditions, retained data and the safe point to resume. Use an authorized representative environment for live claims. |

Schema validation alone cannot establish reference availability, access,
convergence, reachability or data recovery. Report untested behavior honestly.
Keep project verification instructions and audit notes outside the product pages.

### Run a blind review

For a complete rewrite use fresh, independent readers for the three audiences
above. For a narrower change choose the readers affected by it. Use the
`cold-reader` skill's chunker and persona instructions. When delegation is
available and authorized, give each reader a new context without inherited
conversation, implementation details or previous reviews.

1. Choose a real decision and an entry point a reader could find. Prepare
   sequential chunks from the public pages, preserving headings, examples and
   images. Include the linked references necessary for the task or distinguish
   missing excerpts from missing documentation.
2. Give the reader only the persona, objective, isolated chunk directory and
   reading instructions. Keep the source, expected answer, design rationale,
   PR description and author's concerns out of the reader context.
3. Require a reaction before the next chunk. Record first understanding,
   confusion, unanswered questions, engagement, expected outcomes and the
   first point the reader would leave. Continue through the remaining chunks.
4. Ask what the reader would declare, what would happen, how they would
   recognize success and when they would stop. For a risky change, ask what
   could be exposed or lost. Request specific chunk numbers.
5. Check each finding against the actual docs and contract. Fix misleading
   claims, missing prerequisites and navigation problems before opening the PR.
   Recheck the affected paths. If the correction changes a major assumption,
   repeat that part with another fresh reader.

Example brief for the Compose reader, to use with the skill's full protocol.

> You host services with Docker Compose on two machines and want a public
> hostname. You have never used Chomage. Read only the numbered files in the
> supplied directory, one at a time in order. Record your reaction before
> opening each next file. Tell me where you would stop, what you could
> configure confidently and what you would still need to learn. Cite the
> chunks that led to each conclusion.

A reader's suggested solution is evidence of a need. For example, a request
for a rollout command may reveal that the page never defines readiness.
Clarify the observable result and link the status contract. If a reader lacked
a linked example, check whether it was missing from the reading packet before
adding duplicate text. If independent review was unavailable, say so.

### Before opening a PR

- [ ] The affected reader can find the answer from a natural entry point.
- [ ] The CLI and YAML agree on names, prerequisites, defaults and effects.
- [ ] The public reference covers the affected contract and relevant status.
- [ ] Risks appear before the action. Cleanup and retention are explicit.
- [ ] New or moved pages are reachable and existing links still work.
- [ ] Project plans, build mechanics and internal explanations stay outside product pages.
- [ ] Relevant reader findings have been addressed and checks repeated.
- [ ] The PR identifies the actual changes, verification and remaining limitations.
