# Edge

**Design proposal · optional Application · not implemented**

Edge answers one question. **Which IP addresses should clients use to reach this group of machines?** Give the group a name, then publish it under as many DNS names as needed. Changing an address in one place updates every publication that uses it.

| Resource | What you declare | What the controller maintains |
| --- | --- | --- |
| [Entrypoint](#entrypoint) | One receiving Machine and one address or address selector | One IPv4 or IPv6 address associated with that Machine |
| [Edge](#edge-resource) | A set of Entrypoints | The complete mapping from Entrypoints to Machines and addresses |
| [EdgeDomain](#edgedomain) | A DNS name that should follow an Edge | Up to two DNSRecord resources, one per address family |

Edge describes IP topology. It does not configure interfaces, open ports, allocate listeners, change firewalls, forward packets, select backends or probe services. A published address says nothing about which ports work there. A consumer that needs a different set of addresses can use a different Edge sharing some of the same Entrypoints.

## Example

Two machines receive traffic for `www.example.org`. Paris has both address families. Berlin has only IPv4. A second name, `paris.example.org`, should always point to Paris alone. Assume the [Machines](../resources/core/machine.md) already exist.

```yaml
apiVersion: edge.chomage.dev/v1alpha1
kind: Entrypoint
metadata:
  name: paris-v4
spec:
  machine: paris
  address: 192.0.2.10
---
apiVersion: edge.chomage.dev/v1alpha1
kind: Entrypoint
metadata:
  name: paris-v6
spec:
  machine: paris
  address: 2001:db8::10
---
apiVersion: edge.chomage.dev/v1alpha1
kind: Entrypoint
metadata:
  name: berlin-v4
spec:
  machine: berlin
  address: 198.51.100.20
---
apiVersion: edge.chomage.dev/v1alpha1
kind: Edge
metadata:
  name: public
spec:
  entrypoints: [paris-v4, paris-v6, berlin-v4]
---
apiVersion: edge.chomage.dev/v1alpha1
kind: Edge
metadata:
  name: paris-only
spec:
  entrypoints: [paris-v4, paris-v6]
---
apiVersion: edge.chomage.dev/v1alpha1
kind: EdgeDomain
metadata:
  name: website
spec:
  edge: public
  domain: www.example.org
---
apiVersion: edge.chomage.dev/v1alpha1
kind: EdgeDomain
metadata:
  name: paris
spec:
  edge: paris-only
  domain: paris.example.org
```

Once DNS confirms publication, the authoritative records should match this table.

| Name | A | AAAA |
| --- | --- | --- |
| `www.example.org` | `192.0.2.10`, `198.51.100.20` | `2001:db8::10` |
| `paris.example.org` | `192.0.2.10` | `2001:db8::10` |

Remove `paris-v6` from `public.spec.entrypoints` and commit. Flux syncs the changed Edge. Its controller resolves the remaining two Entrypoints. The EdgeDomain controller withdraws only the AAAA resource for `www.example.org`. DNS removes that record set. Neither Paris's own name nor the Entrypoint changes.

Deleting the Entrypoint while either Edge still references it gives a different result. The reference is broken. Both affected publications retain their previous records until the references are repaired.

## API conventions

The three proposed CRDs are namespaced, served at `edge.chomage.dev/v1alpha1`, with a status subresource. Instance declarations live in `chomage-apps`. References are names in the same namespace with a fixed API group and kind. Document order and list order have no meaning. Git contains the user's declarations. Controllers write status and derived children in Kubernetes.

Every status has these fields in addition to the resource-specific fields below. Before the first reconciliation, status may be absent.

| Field | Type | Meaning |
| --- | --- | --- |
| `observedGeneration` | integer | Generation evaluated in the latest comparison, including failed comparisons |
| `conditions` | list keyed by `type` | Standard Kubernetes conditions with status, reason, message, observed generation and transition time |

Each resource reports `Ready`. True means the contract for that resource is satisfied. False identifies a known blocker or pending change. Unknown means the controller cannot establish the result. Messages identify the affected reference and the action needed. Update transition times only when condition status changes.

A current generation alone cannot prove freshness when a dependency changes. Consumers check the referenced objects and their identities as well. A controller may retain the last complete result for diagnosis while blocked. Never use that result to authorize a new write.

## Entrypoint

**CRD** `entrypoints.edge.chomage.dev`

One Entrypoint resolves to exactly one IP address. Use two Entrypoints for a dual-stack machine. The address is the destination clients use. For example, an administrator can declare a router's public address for a machine behind it. The administrator remains responsible for ensuring traffic reaches that machine.

### Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `machine` | string | Yes | Name of a `chomage.dev` Machine |
| `address` | string | Exactly one of `address` or `interface` | Explicit unicast IP literal, without a prefix, scope, brackets or port |
| `interface.name` | string | With `interface` | Exact interface name on the referenced machine |
| `interface.family` | enum | With `interface` | `IPv4` or `IPv6` |

An explicit address is an operator assertion. Derive its family directly. Allow private addresses. Reject unspecified, loopback, link-local, multicast, IPv4-mapped IPv6 and limited broadcast addresses. Compare parsed IPs and emit canonical text.

An interface selector can follow a changing address.

```yaml
apiVersion: edge.chomage.dev/v1alpha1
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

### Status

| Field | Type | Meaning |
| --- | --- | --- |
| `machineUID` | string | UID of the Machine used for the resolution |
| `address` | string | Resolved IP |
| `family` | enum | `IPv4` or `IPv6` |
| `validUntil` | timestamp | Expiry of interface evidence, omitted for explicit addresses |

`Ready=True` with reason `Resolved` means the Machine exists and the address is determined. A missing Machine gives `MachineNotFound`. A failed read gives `Ready=Unknown`. Neither case authorizes removing the address from DNS.

## Edge resource

**CRD** `edges.edge.chomage.dev`

### Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `entrypoints` | set of strings | Yes | One or more distinct Entrypoint names |

One member expresses a fixed address. Several members express simultaneous publication. Every member is required. There is no priority, health filtering or implicit failover. To stop publishing a name, remove its EdgeDomain.

### Status

`status.entrypoints` is the last complete list, keyed and sorted by Entrypoint name. Each entry has the following fields.

| Field | Type | Meaning |
| --- | --- | --- |
| `name`, `uid`, `generation` | string, string, integer | Referenced Entrypoint identity and generation |
| `machine`, `machineUID` | strings | Receiving Machine and observed identity |
| `address`, `family` | string, enum | Resolved IP and family |
| `validUntil` | timestamp, optional | Expiry inherited from the Entrypoint |

`Ready=True` with reason `Resolved` means all declared members have current resolutions. Preserve separate entries even when machines share an IP. Deduplicate only when producing DNS values.

A missing or invalid member gives `Ready=False` with its name and reason. Uncertain evidence gives `Ready=Unknown` unless a known blocker already prevents resolution. Never publish a partial list as a complete topology. A machine being offline does not by itself withdraw an explicitly declared address.

## EdgeDomain

**CRD** `edgedomains.edge.chomage.dev`

An EdgeDomain binds one DNS name to one Edge. It always follows the complete Edge. Several names can independently reference the same Edge.

### Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `edge` | string | Yes | Name of an Edge |
| `domain` | string | Yes | Fully qualified DNS hostname, lowercase ASCII without a trailing dot, wildcard, scheme, path or port |

Use ordinary hostname labels of 1–63 characters, at most 253 characters in total. The first version assumes one unambiguous DNS destination per hostname. If several DNS views could own the same name, DNS must reject ambiguous publication. Separate public and private views for one name need a future DNSRecord contract.

### Status

| Field | Type | Meaning |
| --- | --- | --- |
| `edgeUID` | string | UID of the Edge evaluated |
| `records` | list keyed by `type` | Desired record sets from the last complete comparison |
| `records[].type` | enum | `A` or `AAAA` |
| `records[].name` | string | Kubernetes name of the derived DNSRecord |
| `records[].values` | list of strings | Distinct, numerically sorted addresses for this family |
| `records[].ready` | enum | `True`, `False` or `Unknown` from the current child comparison |

`Ready=True` with reason `Published` requires all desired children to match and report current success, with no obsolete owned records remaining. A successful API write alone gives `PendingDNS`. DNS caches and service reachability are outside this condition.

## Optional DNSRecord contract

DNS is a proposed Application. **DNSRecord is the only DNS API Edge needs.** The following shape illustrates the minimum contract to agree with its author. Edge does not discover zones, select providers, handle credentials or call DNS servers. DNS has no reason to read Edge resources.

```yaml
apiVersion: dns.chomage.dev/v1alpha1
kind: DNSRecord
metadata:
  name: edge-3600fda3-8d81-4478-bd43-23fbfc3f58fc-a
spec:
  domain: www.example.org
  type: A
  values: [192.0.2.10, 198.51.100.20]
```

The example abbreviates generated metadata. Each child has a same-namespace controller owner reference to the EdgeDomain UID. Its stable name uses that UID and the lowercase record type. Edge owns the child spec. DNS owns status and the external record set, including provider selection, TTL defaults, conflict detection and verified withdrawal.

DNSRecord must support changes to the complete value set and safe withdrawal of the previous target on a domain change. DNS must reject competing ownership of the same DNS name and type, including conflicts with independently declared records. A Kubernetes object name alone proves no authority over an external record. DNS must retain enough ownership evidence to clean up after interruption and hold deletion with a finalizer until external cleanup is verified.

| Observation | EdgeDomain response |
| --- | --- |
| API discovery confirms DNSRecord is absent | `Ready=False`, `DNSRecordUnavailable`. Install the DNS API or remove the publication. |
| Discovery fails or the API cannot be read | `Ready=Unknown`, `DNSReadFailed`. Preserve existing children. |
| API exists but access is denied | `Ready=False`, `AccessDenied`. Report the missing operation. |
| Child has no current status, including a retained CRD with no running controller | `Ready=False`, `PendingDNS`. Check the DNS controller. |
| DNS reports a conflict or rejection | Surface the child's reason and resource name. Never take over another record. |
| DNS confirms the exact generation | Count that family as published. |

An old successful condition proves only the last confirmed publication. A retained CRD cannot establish controller liveness. Edge does not inspect another Application's deployment to infer it.

## Operator and reconciliation

Use one Edge operator with three reconcilers. Only the EdgeDomain reconciler needs optional DNS discovery. Start the others even if the DNS API has never existed. Keep the DNS watch independent of startup, retry discovery with backoff and enqueue pending publications when the API becomes available again.

| Reconciler | Observe and enqueue on | Writes |
| --- | --- | --- |
| Entrypoint | Entrypoint, referenced Machine, interface observation changes or expiry | Entrypoint status |
| Edge | Edge and referenced Entrypoint changes, including status and deletion | Edge status |
| EdgeDomain | EdgeDomain, referenced Edge, owned DNSRecord spec, status or deletion, DNS API availability | EdgeDomain status and owned DNSRecord specifications, metadata and deletion requests |

Index references in reverse so a changed address reaches all dependent names. Reconcile from current objects on startup and periodically resync to repair missed events. Schedule expiry checks even without events. Compare normalized results before writing. A converged pass writes nothing.

### Publication and recovery rules

1. Read the current EdgeDomain and resolve its entire dependency chain. Batch independent reads. Verify UIDs, generations, deletion state, current addresses and expiry against the status snapshots. A changed address can leave the Edge generation unchanged. Wait for refreshed status on any mismatch.
2. Group the complete addresses by family. Derive one A resource for a nonempty IPv4 set and one AAAA resource for a nonempty IPv6 set. An empty family is meaningful only after complete resolution.
3. Read existing children. Verify ownership by parent UID before every mutation. A name collision is a conflict. Recheck inputs before writes, use resource versions for updates and UID and version preconditions for deletion. After timeout or conflict, read again.
4. Create or repair desired children. Wait for current DNS confirmation before deleting obsolete owned children. A family change may temporarily leave both record types present. The two records cannot switch atomically. Re-read before reporting success.
5. On explicit EdgeDomain deletion, Kubernetes garbage collection withdraws its children by owner UID even when the Edge is missing. DNSRecord finalizers protect external cleanup. Deleting a referenced Machine, Entrypoint or Edge alone never authorizes withdrawal. A recreated parent cannot adopt its predecessor's children.

To retire the integration, remove EdgeDomains and verify DNSRecord cleanup while both controllers and their grants are available. Removing a controller or deleting a CRD is not a cleanup mechanism. If DNS is unavailable during withdrawal, restore its API and controller and verify external ownership before attempting repair.

### Authority and delivery

Package Edge as an optional Application with its own schemas, validation and tests. Bootstrap retains responsibility for host networking. Update the [ownership matrix](../../.github/OWNERSHIP.md) when these controllers ship.

The operator needs read access to Machines and its own resources, status writes for its three kinds, and conditional access to DNSRecords in the publication namespace. It needs no Talos credentials, provider secrets, Git writer or authority to change Machines. The existing grant to report status on an Application's own definitions does not provide cross-group writes.

Before enabling publication, provide an approved grant and enforce ownership and allowed DNS targets independently through admission and DNS policy. Limit writes to derived A and AAAA children of valid EdgeDomains. Anyone able to change an Entrypoint or Edge can redirect every dependent name. Treat those edits as publication authority. Without the required delegation, report the block and leave DNS unchanged.

## Acceptance checks

- Resolve a fixed address and a dual-stack group with DNS absent. Only EdgeDomain reports the missing API. Installing DNS later requires no Git edit.
- Change one shared address without changing either Edge spec. Verify every dependent name updates and a second pass performs no writes.
- Compare a confirmed family removal with an expired observation, ambiguous interface, broken reference and denied read. Only the confirmed removal withdraws a record.
- Interrupt after creating one family. Restart, reconcile the other family and wait for both current DNS confirmations.
- Delete a child, change its values or substitute a foreign owner. Repair owned drift and refuse foreign ownership.
- Remove and recreate an EdgeDomain with the same name. Verify the old UID's cleanup cannot remove the replacement's records or another publisher's values.
