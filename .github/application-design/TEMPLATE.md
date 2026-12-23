# Designing a Chomage Application

Use this template to write a design that someone can implement without the original discussion. Keep proposals in `.github/application-design/<name>.md` until implementation begins. Move the design to `applications/<name>/DESIGN.md` with the first implementation. See [Edge](edge.md) for a worked example.

Copy the numbered headings below and replace the prompts with concrete decisions, field contracts and examples. Give the document the Application's name and implementation status. Use consistent names in YAML, status, diagrams and reconciliation rules. Link each missing guarantee to its issue beside the behavior it blocks. An open proposal supplies no runtime guarantees.

Use [IMPLEMENT.md](IMPLEMENT.md) for the implementation handoff. [#78](https://github.com/theking90000/chomage/issues/78) tracks the work needed for a PR confined to one Application directory. Include only the dependencies relevant to this design.

## 1. Role and design decisions

Start with one desired outcome the Application must maintain. Trace a declaration from its source to the observable result. Then explain what happens when its owner changes or withdraws it.

Write user documentation for readers who know the domain and are new to Chomage. Describe the Application’s intended behavior. Respect what the author has chosen to leave implicit.

Keep implementation status separate. For each gap between the intended behavior and the current schema or runtime, record the affected outcome, issue and acceptance check here. Preserve the intended behavior in the user guide and resource references.

Define the boundary before naming controllers or choosing software.

- **Purpose.** What repeated coordination, duplicated knowledge or independent lifecycle justifies this Application? Can an existing public resource already express the intent?
- **Scope.** Which facts does the Application own? Which effects does it request from another owner? Which decisions stay outside its authority?
- **Evidence.** What proves convergence? What remains unknowable from that evidence?
- **Independence.** What still works if an optional integration is absent? What concrete requirement would justify any change to core or bootstrap?

Record decisions that would otherwise be easy to reverse accidentally. Give the motivating example, the selected rule and its consequence. Keep a rejected alternative only when it explains a real constraint.

For example, an Edge groups IP addresses. Ordinary A and AAAA records express no port choice. Filtering members by a port would change the meaning of the shared topology. That explains why port allocation stays outside Edge.

### Trace one declaration

Include a minimal, internally consistent YAML example. Show the resulting resources or external state. Change one input and identify exactly which output changes. Contrast an intentional removal with an unavailable observation. This example should exercise the central ownership decision without introducing a hypothetical downstream product.

A small diagram is useful when there are several owners. Label the direction of references, ownership and writes. A reference does not imply deletion authority.

## 2. CRDs and validation

**A resource’s spec declares desired state.** Its meaning is independent of how the declaration reaches the reconciler. Git gives users a durable, versioned way to express intent. An authorized controller can also derive desired state from its own inputs and maintain the resource directly through the Kubernetes API.

For example, a user can declare a DNSRecord in Git, or Edge can derive one from an EdgeDomain. In both cases the DNS reconciler maintains the record set described by the same spec and reports the same status. It needs no knowledge of Git or Edge.

For each resource, distinguish who maintains the spec from who reconciles its effects. Give each managed field one authoritative writer. For derived state, explain how the parent controller reconstructs missing children, updates them when inputs change and withdraws them when the requirement ends.

| Question | Where the answer belongs |
| --- | --- |
| What durable choice must the user make? | A field in the owning declaration |
| What can be named, reused or retired independently? | A resource |
| What association can exist or disappear independently of either side? | A relationship resource |
| What can be computed from existing declarations or observed infrastructure? | A computation or current observation |
| What must another controller maintain on this parent's behalf? | A derived child in the target system |
| What did reconciliation establish? | Status on the resource responsible for the result |
| What only matters to the implementation? | Internal code |

Give each new CRD a reason to exist. Prefer references to copying addresses, credentials or other facts. Keep durable user choices in instance YAML. Derive children from current intent and observations. Explain how ownership, namespace and writer permissions prevent competing changes without a per-kind Git exclusion list.

### Shared API conventions

Specify the API group, served version, scope, namespace, declaration identity and reference rules. Explain how missing, deleting or recreated targets affect resolution. Distinguish references by name from ownership tied to a live UID.

Use an eligible publisher-controlled group for an independent chart. Official groups such as `dns.chomage.dev` depend on [#71](https://github.com/theking90000/chomage/issues/71), which proposes explicit Registry delegation of unused single-label subgroups. The apex, platform groups and existing owners remain protected.

Describe what the CRD schema can check, what the offline CLI defers without schemas and what the editor can verify against established definitions. Keep domain decisions in the owning reconciler. Show how it handles incomplete inputs, conflicting claims and related resources arriving in either order. Include one example that passes schema validation but must block an effect. Avoid compiled Application validators in the CLI or editor and extra validation frameworks ([#70](https://github.com/theking90000/chomage/issues/70)).

### Repeat for each kind

State the kind, plural, CRD name, creator, authoritative writers and deletion semantics. Identify whether declarations are handwritten, derived or both. If both are possible, explain how to prevent competing writers.

#### Spec

| Field | Type | Required or default | Meaning and constraints |
| --- | --- | --- | --- |
| `field` | Exact wire type | Required, optional or conditional | Units, range, valid combinations, reference target and behavior when omitted |

Specify list and map semantics, canonical forms, mutually exclusive alternatives and immutable fields where relevant. Describe changes that require replacement. Include an example when shape alone leaves a choice ambiguous.

#### Status

| Field | Type | Meaning and validity |
| --- | --- | --- |
| `field` | Exact wire type | Producer, evidence, when it changes and when to clear or retain it |

Define precisely what `Ready=True` proves. Name the important False and Unknown reasons and what restores progress. Specify observed generation, dependency freshness, expiry and how a status reader recognizes stale data. State what survives a failed read. Account for a dependency changing while the parent's generation stays constant.

Keep status useful to a fresh reader. Avoid storing execution history that the controller must replay to recover. Explain how a requested effect becomes a verified result.

## 3. Integration contracts

**Describe only what this Application needs to know.** Its CRDs already describe the public surface. Leave downstream usage to the design of the Application that needs it.

For example, Edge needs the identity of a Machine and the public DNSRecord contract. The Edge design should explain how it derives and observes DNSRecords. It has no reason to discuss an HTTP Application. The DNS design in turn needs no Edge-specific behavior.

For each required or optional dependency, identify:

- The exact public kind, group, supported version, scope and identity used for discovery.
- Which fields or conditions are read, which fields are written, who owns the result and which credentials stay with that owner.
- How to derive the desired child, name it stably, detect conflicts and verify readiness for its current generation.
- What happens when the API is absent, incompatible, forbidden, temporarily unreadable, installed late or retained after its controller disappears.
- How withdrawal, replacement, interrupted cleanup and loss of the provider affect existing state.

Use the smallest public contract sufficient for the effect. Do not prescribe another Application's internals. If its API does not exist yet, distinguish the guarantees required from a suggested wire format. Name the unresolved decision and which part of the design depends on it. If there are no dependencies, say so briefly.

### Bundled dependencies

If the Application bundles an upstream controller, explain how it pins, installs, upgrades and retires that dependency. Specify the approved source of its definitions, the writer's scope and what happens if another installation already owns the API. Show why an object outside that scope cannot cause an effect. [#75](https://github.com/theking90000/chomage/issues/75) tracks support for protected upstream definitions.

In the [proposed DNS installation](https://github.com/theking90000/chomage/issues/77), DNS bundles ExternalDNS so users declare only one Application. [#76](https://github.com/theking90000/chomage/issues/76) tracks how to prove publication and withdrawal and how to keep an empty source from causing deletion during recovery.

## 4. Operator and reconciliation

Map each managed effect to one authoritative reconciler. Several reconcilers may share a process. Explain any split required by trust, lifecycle or execution environment.

| Reconciler | Primary object | Other observations and triggers | Authorized writes | Proof of convergence |
| --- | --- | --- | --- | --- |
| Name | Group and kind | Dependencies, expiry, drift | Exact fields or effects | Observable result |

### Reconciliation decisions

For each reconciler explain how it derives a plan from current valid intent and observations. A decision table is often clearer than a chronological procedure.

| Desired state | Observed state | Permitted action | Result to verify |
| --- | --- | --- | --- |
| Present | Confirmed absent | Create within the approved boundary | Correct identity, spec and eventual readiness |
| Present | Owned and different | Conditionally change owned fields | Re-read the result |
| Present | Matching | No spec write | Current readiness and any remaining status difference |
| Withdrawn | Proven obsolete and owned | Remove only the withdrawn effect | Actual cleanup, including external state |
| Invalid or incomplete | Any | Report the blocker and preserve existing effects | A valid declaration or fresh evidence |
| Any | Unknown or conflicting ownership | Stop the affected mutation | Successful observation or resolved conflict |

Replace generic rows with decisions specific to the Application. Identify independent reads, prerequisites for dependent writes, conflicts between inputs, and who combines shared contributions. Explain how a second converged pass avoids every unnecessary write.

### Watches, drift and recovery

Describe reference indexes, status-only events, deletion events, resync, time-based expiry and retry behavior. An event triggers a fresh comparison. Specify which reads can use cached data and which preconditions must be checked again before mutation.

Interrupt the design after each write. Explain how a new process discovers what remains after a timeout, a partial update, a resource-version conflict or deletion and recreation under the same name. Cover drift repair, ownership checks, safe cleanup, finalizers where necessary and what happens if the controller itself is removed. Identify any non-atomic transition and its visible consequences.

## 5. Delivery and authority

### Installation and release

Show the smallest installation from an approved [Registry](../../docs/resources/core/registry.md). Official optional charts are installed by declaring an [Application](../../docs/resources/core/application.md). Explain what remains absent when only the Registry exists. Leave the [platform bundle](../../distribution/README.md) unchanged for independent charts.

Describe the release artifacts, dependencies and local checks under `applications/<name>/`. Keep chart definitions in `chart/crds/`, user guidance in `docs/` and CRD references in `docs/resources/`. Go Applications own their module. Link pending [package publication](https://github.com/theking90000/chomage/issues/69) or [standalone builds](https://github.com/theking90000/chomage/issues/70) only where relevant.

### Authority

Trace handwritten intent through editing and Flux sync, and derived intent through the parent's Kubernetes writes. Identify who can cause each effect, including indirectly by editing a reference. Consult the [ownership matrix](../OWNERSHIP.md). Separate runtime access, Git editing and credential use.

Start with existing grants. For each additional permission, specify the ServiceAccount, namespace, native Kubernetes RBAC rule, purpose, approver and revocation condition. Explain how an upgrade requesting wider access or a recreated Application is handled. A package can request rights but cannot approve them. [#72](https://github.com/theking90000/chomage/issues/72) tracks this work.

Where RBAC cannot express a restriction, identify the narrowest necessary enforcement and what stays disabled without it. For example, how does admission prevent a finalizer patch from changing the spec? Avoid inventing another permission vocabulary.

### Credentials and recovery

If credentials are needed, distinguish who can decrypt the stored bytes from who can receive plaintext. Describe the approved consumer, who can replace its workload or mount its Secret, and what non-secret evidence other reconcilers need. Explain rotation, withdrawal, provider-side revocation and recovery after workstation or cluster loss.

[Opaque Keys](https://github.com/theking90000/chomage/issues/73) and [restricted delivery](https://github.com/theking90000/chomage/issues/74) are separate proposals. Keep credential formats with the Application. Explain what actually enforces isolation. Introduce a separate binding only when the relationship needs an independent lifecycle.

Close with the smallest set of tests that demonstrates the design. Identify what can ship independently, which effects remain blocked and how to verify the missing guarantees.
