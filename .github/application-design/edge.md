# Edge Application design

**Status** — Proposed optional distribution component. No Edge or DNS controller ships today. This is the implementation specification for the first version. Publication follows the proposed [DNSRecord contract](dns.md#dnsrecord).

1. [Role and design decisions](#1-role-and-design-decisions)
2. [CRDs and validation](#2-crds-and-validation)
3. [Integration contracts](#3-integration-contracts)
4. [Operator and reconciliation](#4-operator-and-reconciliation)
5. [Delivery and authority](#5-delivery-and-authority)

## 1. Role and design decisions

Edge maintains a named set of IP addresses for a group of machines. Each optional DNS publication follows that set. An address change must propagate to every dependent name without editing the publication declarations.

| Resource | What you declare | What the controller maintains |
| --- | --- | --- |
| [Entrypoint](#entrypoint) | One receiving Machine and one address or address selector | One IPv4 or IPv6 address associated with that Machine |
| [Edge](#edge-resource) | A set of Entrypoints | The complete mapping from Entrypoints to Machines and addresses |
| [EdgeDomain](#edgedomain) | A DNS name that should follow an Edge | One DNSRecord per distinct IP address |

Edge describes IP topology. It does not configure interfaces, open ports, allocate listeners, change firewalls, forward packets, select backends or probe services. A published address says nothing about which ports work there.

### Why three resources

An Entrypoint has an independent address source and can participate in several Edges. An Edge names a reusable set of receivers. An EdgeDomain has a separately revocable publication lifecycle. Combining the three would force every DNS name to repeat its topology or force every topology to have a DNS name.

| Decision | Consequence for implementation |
| --- | --- |
| One address per Entrypoint | A machine can participate over IPv4 and IPv6 independently. Do not select every address of a family. |
| Membership is explicit | A single member and multiple members cover fixed and replicated publication. Never infer priority from list order. |
| One name follows one whole Edge | DNS A and AAAA values cannot describe port-specific membership. No Listener, PortClaim, backend selector or service readiness input belongs in this graph. |
| DNS is optional | Creating an Edge has no external effect. Only an EdgeDomain authorizes a request to publish. |
| References and ownership differ | A dependent may disappear without deleting a shared input. Only the derived DNSRecords are owned children. |
| No automatic failover | Publication of multiple addresses offers clients multiple destinations. It does not promise a selection order, healthy destinations or a failover time. |

Only explicit membership changes alter the set of Entrypoints. Withdrawing an address can leave cached clients using it. Closing access or retiring infrastructure requires separate coordination.

### Reference and write graph

```text
Machine  <── Entrypoint  <── Edge  <── EdgeDomain
                                         │
                                    owns specs
                                         │
                          DNSRecords (one per address)
                                         │
                                   DNS reconciler
                                         │
                                external record sets
```

Arrows on the first line point from a declaration to its input. Events propagate in reverse. Each reconciler reads current inputs and maintains its own result. No step requires another reconciler's execution history.

### Worked example and withdrawal semantics

Two machines receive traffic for `www.example.org`. Paris has both address families. Berlin has only IPv4. A second name, `paris.example.org`, should always point to Paris alone. Assume the [Machines](../../docs/resources/core/machine.md) already exist.

```yaml
apiVersion: edge.chomage.dev/v1
kind: Entrypoint
metadata:
  name: paris-v4
spec:
  machine: paris
  address: 192.0.2.10
---
apiVersion: edge.chomage.dev/v1
kind: Entrypoint
metadata:
  name: paris-v6
spec:
  machine: paris
  address: 2001:db8::10
---
apiVersion: edge.chomage.dev/v1
kind: Entrypoint
metadata:
  name: berlin-v4
spec:
  machine: berlin
  address: 198.51.100.20
---
apiVersion: edge.chomage.dev/v1
kind: Edge
metadata:
  name: public
spec:
  entrypoints: [paris-v4, paris-v6, berlin-v4]
---
apiVersion: edge.chomage.dev/v1
kind: Edge
metadata:
  name: paris-only
spec:
  entrypoints: [paris-v4, paris-v6]
---
apiVersion: edge.chomage.dev/v1
kind: EdgeDomain
metadata:
  name: website
spec:
  edge: public
  domain: www.example.org
---
apiVersion: edge.chomage.dev/v1
kind: EdgeDomain
metadata:
  name: paris
spec:
  edge: paris-only
  domain: paris.example.org
```

Edge derives three DNSRecords for `www.example.org` and two for `paris.example.org`. With no other contributors, DNS combines those five requests into four verified record sets.

| Name | A | AAAA |
| --- | --- | --- |
| `www.example.org` | `192.0.2.10`, `198.51.100.20` | `2001:db8::10` |
| `paris.example.org` | `192.0.2.10` | `2001:db8::10` |

Remove `paris-v6` from `public.spec.entrypoints` and commit. Flux syncs the changed Edge. Its controller resolves the remaining two Entrypoints. The EdgeDomain controller withdraws only the AAAA resource for `www.example.org`. DNS removes that record set because it has no other contributors. Neither Paris's own name nor the Entrypoint changes.

Deleting the Entrypoint while either Edge still references it gives a different result. The reference is broken. Both affected publications retain their previous records until the references are repaired.

## 2. CRDs and validation

### Shared wire contract

The three proposed CRDs are namespaced, served at `edge.chomage.dev/v1`, with a status subresource. Instance declarations live in `chomage-apps`. References are names in the same namespace with a fixed API group and kind. Document order and list order have no meaning. Git contains the user's declarations. Controllers write status and derived children in Kubernetes.

Follow the [catalog parser](../../configuration/catalog/schema.go) and [resource reader](../../configuration/resources/reader.go). Each CRD has one served storage version, no conversion webhook, a required object spec, structural OpenAPI schema and a typed status. Use `EntrypointList`, `EdgeList` and `EdgeDomainList`. Use the lowercase kind for the singular. Expose Ready and Reason as printer columns plus Address for Entrypoint and Domain for EdgeDomain.

- Validate declaration names and reference strings as DNS-1035 labels, at most 63 characters. These are Chomage resource names. The DNS hostname field follows different rules.
- Omitted optional fields are absent. Reject nulls, unknown spec properties, empty strings, duplicate members and empty topology. Do not default an address family or derive a domain from metadata.
- Use `x-kubernetes-list-type: set` for membership. Use map lists keyed by `type` for conditions and by `name` for records and resolved members. Emit deterministic order regardless of the order returned by the API.
- Validate a whole proposed collection after decoding every document. Reject dangling Machine, Entrypoint and Edge references. Allow simultaneous changes which remove all dependents or repoint them. Never require the DNS API, live addresses or provider credentials to validate Git.
- Enforce local shape at admission. Use typed checks for address semantics and relationships, including at reconciliation time. Schema validation alone cannot prove cross-object uniqueness. Flux may present transiently incomplete graphs while applying an otherwise valid revision. Do not make admission depend on object creation order.

Every status has these fields in addition to the resource-specific fields below. Before the first reconciliation, status may be absent.

| Field | Type | Meaning |
| --- | --- | --- |
| `observedGeneration` | integer | Generation evaluated in the latest comparison, including failed comparisons |
| `conditions` | list keyed by `type` | Standard Kubernetes conditions with status, reason, message, observed generation and transition time |

Each resource reports `Ready`. True means the contract for that resource is satisfied. False identifies a known blocker or pending change. Unknown means the controller cannot establish the result. Messages identify the affected reference and the action needed. Update transition times only when condition status changes.

A current generation alone cannot prove freshness when a dependency changes. Reconciliation checks referenced objects and their identities as well. Never use a stale result to authorize a new write.

#### Condition and snapshot rules

Use a single `Ready` condition initially. Store observed generations as int64. Conditions contain `type`, `status`, `observedGeneration`, `reason`, `message` and RFC 3339 `lastTransitionTime`. Keep diagnostic messages stable and bounded. Include the failing kind, name and actionable field. Avoid raw provider errors, dumped specs and credentials.

On a failed resolution, omit the result fields for Entrypoint and Edge. Preserve the last confirmed DNS desired state in the existing children. On a blocked EdgeDomain with no complete topology omit `edgeUID` and `records`. With a complete topology but unreadable DNS children, report desired records with unknown readiness. An empty status is never evidence that a record should be deleted.

| Condition | Required evidence |
| --- | --- |
| Entrypoint `Resolved` | Valid declaration, existing nonterminating Machine, exactly one valid address |
| Edge `Resolved` | Exact declared membership with every current resolution verified |
| EdgeDomain `Published` | Exact current child specs, positive DNS acknowledgement of each generation, verified absence of obsolete children |
| Any `Ready=False` | Known invalid input, missing dependency, pending operation or explicit refusal |
| Any `Ready=Unknown` | Unavailable observation or inconclusive result |

### Entrypoint

**CRD** `entrypoints.edge.chomage.dev`

One Entrypoint resolves to exactly one IP address. Use two Entrypoints for a dual-stack machine. The address is the destination clients use. For example, an administrator can declare a router's public address for a machine behind it. The administrator remains responsible for ensuring traffic reaches that machine.

#### Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `machine` | string | Yes | Name of a `chomage.dev` Machine |
| `address` | string | Exactly one of `address` or `interface` | Explicit unicast IP literal, without a prefix, scope, brackets or port |
| `interface.name` | string | With `interface` | Exact interface name on the referenced machine |
| `interface.family` | enum | With `interface` | `IPv4` or `IPv6` |

An explicit address is an administrator assertion. Derive its family directly. Allow private addresses. Reject unspecified, loopback, link-local, multicast, IPv4-mapped IPv6 and limited broadcast addresses. Compare parsed IPs and emit canonical text.

An interface selector can follow a changing address.

```yaml
apiVersion: edge.chomage.dev/v1
kind: Entrypoint
metadata:
  name: raspberry-lan
spec:
  machine: raspberry
  interface:
    name: eth0
    family: IPv4
```

**Implementation dependency.** The current Machine declaration does not supply a live interface inventory. Ship explicit addresses first. Enable the selector only with a trusted, read-only observation of the named machine's interfaces, bound to verified machine identity and carrying an expiry. Until then reject the selector at validation. Never infer it from the provisioning SSH address, the node hostname or an outbound connection.

For a fresh observation, select assigned, usable unicast addresses of the requested family on that interface. Exclude temporary, tentative and deprecated addresses. Zero matches gives `AddressNotFound`. Multiple matches give `AmbiguousAddress` and require an explicit address. Missing or expired evidence gives `Ready=Unknown`. An interface address does not establish a public NAT mapping.

#### Resolution details

Use Go `net/netip` for parsing, comparison and formatting. Require an empty address zone, reject `Is4In6()`, and apply the unicast checks before formatting with `Addr.String()`. IPv6 case and zero compression must not cause repeated DNS edits. A static address can be shared by multiple machines. Never use an IP as the unique identity of a receiving machine.

The initial CRD requires `machine` and `address` and omits `interface`. When the observation source exists, replace the address requirement with exactly one source and require both interface fields within the selector. Keep any future source-specific logic in the Entrypoint reconciler. Require a complete interface snapshot, Machine UID, evidence of host identity, observation time and validity deadline. Never extend the deadline on a reread. Reject evidence dated in the future or bound to another machine. At expiry, enqueue the Entrypoint and block downstream writes even if the cached condition still reads True.

#### Status

| Field | Type | Meaning |
| --- | --- | --- |
| `machineUID` | string | UID of the Machine used for the resolution |
| `address` | string | Resolved IP |
| `family` | enum | `IPv4` or `IPv6` |
| `validUntil` | timestamp | Expiry of interface evidence, omitted for explicit addresses |

`Ready=True` with reason `Resolved` means the Machine exists and the address is determined. A missing Machine gives `MachineNotFound`. A failed read gives `Ready=Unknown`. Neither case authorizes removing the address from DNS.

### Edge resource

**CRD** `edges.edge.chomage.dev`

#### Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `entrypoints` | set of strings | Yes | One or more distinct Entrypoint names |

One member expresses a fixed address. Several members express simultaneous publication. Every member is required. There is no priority, health filtering or implicit failover. To stop publishing a name, remove its EdgeDomain.

#### Status

`status.entrypoints` is the current complete list, keyed and sorted by Entrypoint name. Each entry has the following fields.

| Field | Type | Meaning |
| --- | --- | --- |
| `name`, `uid`, `generation` | string, string, integer | Referenced Entrypoint identity and generation |
| `machine`, `machineUID` | strings | Receiving Machine and observed identity |
| `address`, `family` | string, enum | Resolved IP and family |
| `validUntil` | timestamp, optional | Expiry inherited from the Entrypoint |

`Ready=True` with reason `Resolved` means all declared members have current resolutions. Preserve separate entries even when machines share an IP. Deduplicate only when producing DNS values.

A missing or invalid member gives `Ready=False` with its name and reason. Uncertain evidence gives `Ready=Unknown` unless a known blocker already prevents resolution. Never publish a partial list as a complete topology. A machine being offline does not by itself withdraw an explicitly declared address.

### EdgeDomain

**CRD** `edgedomains.edge.chomage.dev`

An EdgeDomain binds one DNS name to one Edge. It always follows the complete Edge. Several names can independently reference the same Edge. Several authorized EdgeDomains may contribute to one hostname. Each owns only its own children.

#### Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `edge` | string | Yes | Name of an Edge |
| `domain` | string | Yes | Fully qualified DNS hostname, lowercase ASCII without a trailing dot, wildcard, scheme, path or port |

Use ordinary hostname labels of 1–63 characters, at most 253 characters in total. The first version assumes one unambiguous DNS destination per hostname. If several DNS views could own the same name, DNS must reject ambiguous publication. Edge omits `spec.zone` and cannot select between views.

#### Status

| Field | Type | Meaning |
| --- | --- | --- |
| `edgeUID` | string | UID of the Edge evaluated |
| `records` | list keyed by `name` | One desired child per distinct address, sorted by name |
| `records[].type` | enum | `A` or `AAAA` |
| `records[].name` | string | Kubernetes name of the derived DNSRecord |
| `records[].value` | string | Canonical IP address for this child |
| `records[].ready` | enum | `True`, `False` or `Unknown` from the current child comparison |

`Ready=True` with reason `Published` requires all desired children to match and report current success, with no obsolete owned records remaining. This proves the requested contributions were published. Other authorized answers may coexist. A successful API write alone gives `PendingDNS`. DNS caches and service reachability are outside this condition.

## 3. Integration contracts

### Core Machine

Read the named `chomage.dev/v1` Machine in the same namespace. The reference targets a declaration by name. Its UID identifies the specific live instance behind a status result. Neither Kubernetes Node membership nor a WireGuard NetworkMember is required. A machine outside the cluster can receive traffic. Never infer an address from `spec.provisioning.address`, a hostname lookup or the Kubernetes node address list.

A deleted and recreated Machine invalidates the old resolution immediately. Re-evaluate the declaration and any evidence against the new UID. A static IP can resolve again from the unchanged, explicit assertion. A dynamic address must wait for observations bound to the replacement. Do not require Machine write access, Talos credentials, node agents or newly privileged bootstrap operations for the static case.

### Optional DNSRecord contract

DNS is a proposed Application. **DNSRecord is the only DNS API Edge needs.** This example shows the first of two IPv4 children for `www.example.org`. Edge does not discover zones, select providers, handle credentials or call DNS servers. DNS has no reason to read Edge resources.

```yaml
apiVersion: dns.chomage.dev/v1
kind: DNSRecord
metadata:
  name: edge-5nbacrdjiwd6x6xr5a5i3575vxrdits5wx4iznujiddhbh4bwgzq
spec:
  domain: www.example.org
  type: A
  value: 192.0.2.10
```

The example omits the generated controller owner reference to EdgeDomain UID `3600fda3-8d81-4478-bd43-23fbfc3f58fc`. The second child has its own name and `value: 198.51.100.20`. Edge owns each child spec. DNS combines all live contributions by resolved zone, domain and type, including independently declared records. DNS owns status, provider selection, TTL defaults, conflict detection and verified withdrawal.

Deletion withdraws only that child’s contribution. DNS holds its finalizer until it verifies the remaining set or deletion of the last owned set. An identical value requested elsewhere remains published. Edge verifies cleanup by observing the owned child disappear.

| Observation | EdgeDomain response |
| --- | --- |
| API discovery confirms DNSRecord is absent | `Ready=False`, `DNSRecordUnavailable`. Install the DNS API or remove the publication. |
| Discovery fails or the API cannot be read | `Ready=Unknown`, `DNSReadFailed`. Preserve existing children. |
| API exists but access is denied | `Ready=False`, `AccessDenied`. Report the missing operation. |
| Child has no current status, including a retained CRD with no running controller | `Ready=False`, `PendingDNS`. Check the DNS controller. |
| DNS reports a conflict or rejection | Surface the child's reason and resource name. Never take over another record. |
| DNS confirms the exact generation with unexpired `status.verifiedUntil` | Count that address as published. |

An old successful condition proves only the last confirmed publication. A retained CRD cannot establish controller liveness. Edge does not inspect another Application's deployment to infer it.

## 4. Operator and reconciliation

Use one Edge operator with three reconcilers. Only the EdgeDomain reconciler needs optional DNS discovery. Start the others even if the DNS API has never existed. Use direct reads and scheduled reconciliation for optional DNS. This avoids requiring a DNS informer at startup.

| Reconciler | Observe and enqueue on | Writes |
| --- | --- | --- |
| Entrypoint | Entrypoint, referenced Machine, interface observation changes or expiry | Entrypoint status |
| Edge | Edge and referenced Entrypoint changes, including status and deletion | Edge status |
| EdgeDomain | EdgeDomain, referenced Edge, scheduled discovery of all owned DNSRecords and API discovery | EdgeDomain status and owned DNSRecord specifications, metadata and deletion requests |

Index references in reverse so a changed address reaches all dependent names. Reconcile from current objects on startup and periodically resync to repair missed events. Schedule expiry checks even without events. Compare normalized results before writing. A converged pass writes nothing.

### Controller wiring

Use the [shared manager](../../integrations/kubernetes/controller/manager.go) with one namespace-scoped cache and distinct work queues. Register required watches on Edge kinds and Machine. Model the indexes on the [Network controller](../../applications/networking/operator/network.go). Install indexes before starting the manager.

| Indexed object | Key | Reverse lookup |
| --- | --- | --- |
| Entrypoint | `spec.machine` | Machine event → all Entrypoints for that Machine |
| Edge | each `spec.entrypoints[]` | Entrypoint event → all containing Edges |
| EdgeDomain | `spec.edge` | Edge event → all publications |

Handle deletes, replacements and status-only changes. A generation-only predicate on dependencies would miss address and readiness changes. On a primary object's edit enqueue the object even if the new reference has no target. On index failure report a bounded diagnostic and rely on resync. Do not interpret a failed lookup as an empty set.

The shared watch helper creates informers and checks their synchronization for readiness. Never pass the optional DNS kind to that helper. Use a dynamic client with an explicit supported group, version and plural. Discover only the relevant API group version. Confirm `dnsrecords` is namespaced and serves DNSRecord. Distinguish an unavailable version from a missing object. A 404 during API removal warrants renewed discovery before deciding a child is absent. Treat a mismatched contract as `DNSRecordIncompatible`. Do not guess alternate groups from the kind name.

Use a bounded, jittered requeue while a publication exists. Suggested initial timings are 5 seconds for pending changes and 5 minutes for published records. Back off transient failures to a maximum of 5 minutes. Coalesce discovery across names, invalidate on resource mapping errors and do no DNS work with zero publications. These are scheduling defaults, not user intent. A successful poll with no difference never writes a heartbeat.

### Planning and status writes

Keep address resolution, topology assembly and record comparison as deterministic functions over immutable inputs. Pass the observation time explicitly. The planner returns a result or a blocker with a reason and affected reference. Only the API adapter performs writes. Keep the distinction between absent, present and unknown through the entire comparison.

1. For an Entrypoint, validate the active address source and resolve the live Machine UID. Compute one canonical address or a blocker. A terminating Machine is unavailable. Requeue expiring evidence at its deadline.
2. For an Edge, fetch all distinct member references. Validate name, UID, nontermination, observed generation, condition and source identity. Compare the resolved IP with the current source. Reject a stale snapshot even when membership has not changed. Sort failures by reference so one stable diagnosis appears first. Publish the entire list in a single status update.
3. For an EdgeDomain, perform the publication comparison below. A complete Edge permits derivation of desired values even while DNS is unavailable. Missing DNS must never feed back into Edge readiness.

Calculate all output fields and conditions together. Compare the entire normalized status before issuing one optimistic status update. The [Ready helper](../../integrations/kubernetes/controller/status.go) alone can miss changed addresses when the Ready condition is unchanged. Reuse condition calculation and explicitly account for payload differences. If a status write conflicts, discard the snapshot and retry from a read. Never use a status field as a checkpoint for a pending external action.

### Publication and recovery rules

1. Read the current EdgeDomain and resolve its entire dependency chain. Batch independent reads. Verify UIDs, generations, deletion state, current addresses and expiry against the status snapshots. A changed address can leave the Edge generation unchanged. Wait for refreshed status on any mismatch.
2. Deduplicate canonical IPs within this EdgeDomain. Derive one child per address with `type: A` for IPv4 or `type: AAAA` for IPv6 and the address as `value`.
3. Read existing children. Verify ownership by parent UID before every mutation. A name collision is a conflict. Recheck inputs before writes, use resource versions for updates and UID and version preconditions for deletion. After timeout or conflict, read again.
4. Create or repair desired children. Wait for current DNS confirmation before deleting obsolete owned children. An address replacement can temporarily publish both old and new answers, even within one family. Re-read before reporting success.
5. On explicit EdgeDomain deletion, Kubernetes garbage collection withdraws its children by owner UID even when the Edge is missing. DNSRecord finalizers protect external cleanup. Deleting a referenced Machine, Entrypoint or Edge alone never authorizes withdrawal. A recreated parent cannot adopt its predecessor's children.

### Child identity and comparison

Name each child `edge-` followed by lowercase unpadded base32 of SHA-256 over the UTF-8 string `<EdgeDomain UID>/<canonical IP>`. Reordering members or removing one of two Entrypoints with the same IP leaves the name unchanged. Admission reserves this name pattern and checks the formula and unique controller owner.

List DNSRecord metadata in `chomage-apps` and select children by controller owner UID, including terminating ones. Batch this inventory across publications. Fetch full objects for owned and expected names. A failed or partial list blocks cleanup and positive status. This discovers obsolete addresses after a restart without relying on previous status. Never mutate a foreign child or trust a name alone.

The owner reference contains `apiVersion: edge.chomage.dev/v1`, `kind: EdgeDomain`, the parent name and UID, and `controller: true`. Leave `blockOwnerDeletion` unset. An address change creates a different child. A hostname change patches only `domain` on continuing children. DNS verifies the new target and retirement of the old contribution before acknowledging the generation.

| Desired address | Observed child | Decision |
| --- | --- | --- |
| Either | Unknown, foreign owner or malformed owner reference | Block mutation and explain the failed read or ownership conflict |
| Present | Confirmed absent | Create the complete child with its owner reference in one request |
| Present | Owned and terminating | Wait for deletion and re-read before recreating |
| Present | Owned, only domain differs | Conditionally patch domain, preserving DNS status, finalizers and unrelated metadata |
| Either | Inconsistent type, address, name or unexpected zone | Block mutation and report the invalid child |
| Present | Exact spec, stale or absent acknowledgement | Wait without resubmitting |
| Present | Exact spec, current negative condition | Report the DNS refusal or pending reason |
| Present | Exact spec, current positive condition | No write |
| Absent | Owned, nonterminating | Withdraw only after all desired addresses are confirmed |
| Absent | Owned and terminating | Wait for verified cleanup |
| Absent | Confirmed absent | No write |

Check blockers across all children before mutation. Treat addresses as sets for comparison. An exact spec match with a stale positive condition still means pending. Require DNSRecord's Ready condition to refer to its current generation and identity. Recheck before the earliest DNS verification expiry and treat expired evidence as pending. Report a terminating child as pending even when it still carries a positive condition.

Use the cache to schedule work and an uncached reader to recheck relevant inputs before mutations. Compare parent UID and generation, the referenced Edge UID and spec, each Entrypoint UID, generation and address evidence, and Machine UIDs. Reject incomplete or superseded reads. Do not compare resource versions numerically across objects. Kubernetes offers no atomic snapshot across these resources. A concurrent change can race a conditional child write. Bound the effect to the owned child, re-read after each mutation and plan again. Never roll back by replaying a previous diff.

### Interruption and conflict cases

| Observation after restart | Next decision |
| --- | --- |
| A exists, AAAA creation timed out | Read both. Create only if absent. Never infer failure from the timeout. |
| A previously existed and only AAAA is now desired | Publish AAAA and wait for confirmation before deleting A. If confirmation fails, keep A and report incomplete convergence. |
| DNS is unavailable during an address change | Report the blocked name. Recompute from the latest topology when DNS returns, skipping superseded addresses. |
| Two EdgeDomains publish the same IP at one name | Each maintains a distinct child. DNS publishes one answer until the last contribution ends. |
| Two Entrypoints share an IP in one Edge | Removing one leaves the child unchanged. Removing the last reference withdraws the child after replacement addresses are verified. |
| Last valid answer is stale because a member disappeared | Retain children and name the unresolved member. Only valid replacement intent or explicit parent deletion permits withdrawal. |
| Parent name was reused during cleanup | Distinct UIDs produce distinct children. DNS removes only the old UID’s contribution and preserves any answer still requested by the replacement. |
| A DNSRecord was manually removed | Recreate from a fresh, complete parent graph after the old object is gone. Never remove a DNS finalizer. |

### Retirement

To retire the integration, remove EdgeDomains and verify DNSRecord cleanup while both controllers and their grants are available. Removing a controller or deleting a CRD is not a cleanup mechanism. If DNS is unavailable during withdrawal, restore its API and controller and verify external ownership before attempting repair.

## 5. Delivery and authority

### Packaging and validation

Package Edge as an optional Application with its own schemas, validation and tests. Bootstrap retains responsibility for host networking. Update the [ownership matrix](../OWNERSHIP.md) when these controllers ship.

The operator needs read access to Machines and its own resources, status writes for its three kinds, and conditional access to DNSRecords in the publication namespace. It needs no Talos credentials, provider secrets, Git writer or authority to change Machines. The existing grant to report status on an Application's own definitions does not provide cross-group writes.

Before enabling publication, provide an approved grant and enforce ownership and allowed DNS targets independently through admission and DNS policy. Limit writes to derived A and AAAA children of valid EdgeDomains. Anyone able to change an Entrypoint or Edge can redirect every dependent name. Treat those edits as publication authority. Without the required delegation, report the block and leave DNS unchanged.

Use the following boundaries when implementing the proposal.

| Location | Responsibility |
| --- | --- |
| `applications/edge/api` and `crds/` | Wire types, group-qualified identities, structural schemas and typed invariants |
| `applications/edge/plan` | Address and membership resolution, per-address child derivation, blockers and conditional differences |
| `applications/edge/operator` | Manager setup, ownership checks, reads, status updates and optional DNSRecord adapter |
| `applications/edge/releases` and `build.py` | Component packaging, placement and dedicated runtime identity |
| [Distribution](../../distribution/README.md) | Select Edge as optional and build CLI and bundle from the same selection. Do not require DNS. |
| [Instance compiler](../../infrastructure/bootstrap/instance/resources.go) | Call Edge-owned relationship validation after collection assembly for CLI and editor transactions |

The [catalog](../../configuration/catalog/schema.go) reserves groups under `chomage.dev`. These proposed groups therefore assume distribution-owned definitions. Do not add a bypass for external charts. An independent implementation must use its own authorized group. The optional DNSRecord adapter must only address the agreed API identity. A local schema cannot authorize a target.

Flux syncs the three declarations through the [distribution group selection](../../integrations/flux/resources/split.go). Only the EdgeDomain reconciler generates DNSRecords. Keep all derived children outside the Git inventory. Do not put typed Edge logic in the YAML reader or special-case it in the editor.

### Runtime permissions

| Target in `chomage-apps` | Required access |
| --- | --- |
| Machines | get, list, watch |
| Entrypoints, Edges, EdgeDomains | get, list, watch |
| Their status subresources | get, update |
| DNSRecords, when authorized | get, list, create, patch, delete |
| DNSRecord status and finalizers | No writes |
| DNS API discovery | Read supported resource discovery only. No CRD mutation. |

Use the [platform inventory](../../integrations/flux/resources/platform.go) to derive installer and runtime boundaries. The [isolated provider grant](../../applications/core/access/grants.go) only covers observation and status on its own APIs. A new approved cross-group grant and enforcement rules are implementation prerequisites. Keep the DNS grant conditional on verified API identity and approved policy. Do not grant wildcard verbs or access to all API groups.

Listing metadata minimizes data read, though namespace list permission also allows reading unrelated DNSRecords. Account for that visibility in grant approval. RBAC alone cannot constrain the domain, parent UID or address on a create request. Admission must independently verify the caller, namespace, live parent and derived identity, permitted hostname scope, matching address and family, omitted zone and allowed changes. Protect the old object on updates and deletes. Preserve DNS-owned metadata and reject unrelated spec fields. Account for Kubernetes garbage collection of orphans separately from operator-initiated deletion. If the required policy cannot be enforced, leave DNS publication disabled. An installed CRD or a reference in Git confers no authority.

### Implementation sequence and outstanding decisions

1. Ship static Entrypoint and Edge resolution with the typed schemas and shared validation. Permit EdgeDomain declarations to report a missing dependency without blocking the rest of Edge.
2. Verify per-address publication, aggregation, acknowledgement and cleanup against the DNS design. Implement the authorized adapter only once those guarantees and admission constraints exist.
3. Add interface selection only after choosing an authenticated observation source, its freshness bound and invalidation rules. An address discovered through an external router would need a separate source contract.

The initial design intentionally leaves DNS view selection, wildcard names, TTL customization and automated failover outside the API. Revisit them only when their owning resource and required evidence are clear.
