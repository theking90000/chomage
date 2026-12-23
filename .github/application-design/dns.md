# DNS

**Status** — Proposed optional Application. Nothing here ships today. The record and zone contracts are a first draft. Backend selection, credential delivery and external ownership evidence remain open.

## 1. Role and design decisions

Maintain one complete DNS record set in an existing hosted zone. A caller supplies the name, type and desired answers. The DNS Application resolves the destination and requests publication through an existing DNS controller. Only that controller talks to the provider.

A direct backend resource would leave each caller responsible for routing, ownership conflicts and interpreting backend status. DNS centralizes those decisions. Core needs no DNS routing logic. Registration, delegation, hosted zone creation, cluster service discovery and recursive resolution stay outside this Application.

### Trace one declaration

With an approved zone for `example.org`, the entire publication is

```yaml
apiVersion: dns.chomage.dev/v1alpha1
kind: DNSRecord
metadata:
  name: named
spec:
  domain: www.example.org
  type: A
  value: 1.1.1.1
```

Flux syncs the declaration into `chomage-apps`. DNS selects the zone, checks the claim and derives one backend request. The backend maintains exactly `www.example.org. A 1.1.1.1` in that zone. DNS reports success after the backend verifies the set. This says nothing about delegation, cached answers or service health.

Changing `value` to `1.0.0.1` replaces the sole answer. To serve both, replace `value` with `values: [1.1.1.1, 1.0.0.1]`. A second declaration for the same set would compete with the first. An AAAA declaration is independent.

Deleting the record withdraws the owned A set. Losing access to the zone leaves the request intact and blocks verification. Neither event authorizes deleting the zone or unrelated records.

## 2. CRDs and validation

Both kinds are namespaced in `chomage-apps`, served and stored at `dns.chomage.dev/v1alpha1`, with required object specs and status subresources. Identity is group, kind and name. References are same-namespace names of a fixed kind. Use DNS-1035 labels up to 63 characters for resource names and references. Resolve live UIDs before acting. Reusing a name never transfers ownership.

### DNSRecord

Plural `dnsrecords`, CRD `dnsrecords.dns.chomage.dev`. Flux maintains handwritten specs. An authorized parent controller may instead maintain a child directly, with a reserved name and controller owner reference to its live UID. Admission separates those writers. Both paths have identical publication semantics. DNS alone writes status and its cleanup finalizer.

| Spec field | Wire type | Contract |
| --- | --- | --- |
| `domain` | string | Required full owner name, including the zone apex when appropriate |
| `type` | string | Required, initially `A` or `AAAA`, immutable |
| `value` | string | One address. Exactly one of `value` and `values` is required |
| `values` | array of strings | Nonempty complete set, including a possible singleton. Order has no meaning |
| `zone` | string | Optional DNSZone name. Omit for automatic selection |

Use lowercase ASCII hostname labels of 1–63 characters, no leading or trailing hyphens, at most 253 characters overall. Reject wildcard names and trailing dots. Parse addresses with Go `net/netip`, require the matching family and reject scoped and IPv4-mapped IPv6 addresses. Reject duplicates after normalization. Compare sorted canonical sets. Keep the submitted spelling in Git. Leave TTL to the backend. Other types need their own value and coexistence rules before inclusion.

### DNSZone

Plural `dnszones`, CRD `dnszones.dns.chomage.dev`. An administrator declares a reusable publication destination. Flux owns the spec. DNS owns status and protects the binding during cleanup. Removing this resource retires access to an existing zone. It never requests deletion of the hosted zone.

```yaml
apiVersion: dns.chomage.dev/v1alpha1
kind: DNSZone
metadata:
  name: example
spec:
  domain: example.org
  provider: cloudflare
  key: example-dns
```

| Spec field | Wire type | Contract |
| --- | --- | --- |
| `domain` | string | Required immutable zone apex, same syntax as the record domain |
| `provider` | string | Required immutable identifier from the supported backend profiles. `cloudflare` illustrates a candidate |
| `key` | string | Required reference to an encrypted `chomage.dev/v1` Key for that profile |
| `zoneID` | string | Optional immutable provider identifier when exact apex lookup alone is ambiguous. Verify the apex even when supplied |

Require one verified external zone identity including provider, account and hosted zone ID. Reject duplicate bindings to that identity. A credential rotation must resolve to the same destination. A change of destination requires a new binding. Keep the old credential usable through cleanup.

A Key already has an independent rotation and recovery lifecycle. A DNSCreds object pointing at the same Key would add no decision. Revisit a separate account resource if multiple zones need to share independently managed provider settings.

### Zone resolution

1. Read the complete declared zone inventory. Match the exact apex or a suffix beginning at a label boundary. `badexample.org` never matches `example.org`. Do not infer a registrable domain or search every zone accessible to a credential.
2. With `spec.zone`, require that exact matching zone and authorization for it. Never fall back. Otherwise keep only matches with the most labels. For `www.eu.example.org`, prefer `eu.example.org` over `example.org`.
3. No match gives `ZoneNotFound`. A tie gives `AmbiguousZone` and requires an explicit name. Include pending and terminating zones in selection. Check readiness and authorization **after** selection so a broken child zone cannot redirect writes to its parent.
4. Recompute on inventory changes. If an existing request would switch destinations through inference, freeze it with `ZoneChanged`. Require an explicit selection to move it. A recreated binding also requires fresh identity verification. Never infer cleanup authority from the new match.

An explicit parent zone targets that zone only. It cannot change which servers are authoritative below a delegation. The conflict key is verified external zone identity, canonical owner name and type.

### Validation and status

Use structural schemas for required fields, patterns, enums and set lists, with admission rules for exclusivity and immutability. Reject unknown spec fields, nulls and empty strings. Typed checks on the complete proposed Git collection validate addresses, Key compatibility, zone resolution and detectable duplicate claims. Permit removal of references and targets together. Offline checks cannot establish provider identity or see derived claims. Repeat checks against live resources regardless of Flux ordering. Incomplete inputs block the affected comparison.

| Status field | Wire type | Evidence |
| --- | --- | --- |
| `observedGeneration` | int64 | Latest generation evaluated, including failures |
| `conditions` | array of metav1.Condition keyed by type | One `Ready` condition with matching observed generation, stable reason, safe diagnostic and transition time |
| `zoneID` on DNSZone | string | Last verified opaque external identity, retained through failed reads to detect destination changes |
| `zone` on DNSRecord | object | Last verified binding with string `name`, `uid`, `zoneID` and int64 `generation`. Omit before first verification |
| `verifiedUntil` | RFC 3339 string | Expiry of positive backend evidence. Omit on failure |

Zone readiness requires a verified exact destination and usable backend configuration. Record readiness requires an exact owned set for this generation and verified retirement of previous targets. Use `Ready=False` for known blockers such as `ClaimConflict`, `KeyUnavailable` or `PendingPublication`, and `Unknown` for unreadable dependencies or expired evidence. Retained identity fields alone authorize nothing.

Readers require a live object, current generation and unexpired positive evidence. DNS also checks dependencies afresh before mutations. Bound record validity by zone and backend validity. Renew only on fresh verification near expiry. The backend must supply bounded evidence or support an explicit fresh check. A retained successful status cannot stay valid indefinitely after the controller stops.

## 3. Integration contracts

### Publication backend

First candidate to evaluate is [ExternalDNS with its CRD source](https://kubernetes-sigs.github.io/external-dns/latest/docs/sources/crd/). DNS would maintain a namespaced `externaldns.k8s.io/v1alpha1` DNSEndpoint in a restricted backend namespace. For the example, the derived spec is

```yaml
spec:
  endpoints:
    - dnsName: www.example.org
      recordType: A
      targets: ["1.1.1.1"]
```

Route the request to exactly one writer constrained to the verified zone, managed types and stable ownership scope. A domain filter alone cannot distinguish two zones with the same apex. Exclude other sources and unrelated writers. Keep this translation internal so callers never need backend annotations or credentials.

**Selection gate.** The documented DNSEndpoint status exposes observed generation. That alone cannot establish publication or withdrawal. Before selecting a backend, demonstrate all of the following through its public contracts.

- Resolve and constrain the exact zone. Reject foreign sets, including identical answers. Protect incompatible records at the same name.
- Establish durable ownership per claim and guard against stale updates and deletes. Demonstrate that missing source data or a lost cluster cannot cause mass pruning.
- Verify the current complete set and report conflicts. Verify external cleanup even after a timeout. Kubernetes child disappearance and public DNS lookups alone cannot prove this.
- Preserve the old publication while prerequisites for a move are missing. Demonstrate recovery after replacing the cluster without adopting unrelated data.

If the CRD source cannot meet these requirements, evaluate a controller with per-set status and verified finalization before writing provider code. No second provider writer or direct provider fallback. The exact backend version, routing mechanism, evidence fields and cleanup protocol block enabling publication.

### Credential custody

The [Key](../../docs/resources/core/key.md) contract supplies `spec.type` and encrypted `spec.encrypted`. A supported DNS credential profile and a restricted delivery mechanism are prerequisites. Do not assume arbitrary Keys can already be mounted. Only the approved credential owner may materialize a scoped Secret for the selected backend identity. DNS needs a non-secret binding result, including Key UID and revision, with no plaintext or general Secret access. A missing, replaced or unreadable Key invalidates readiness until reverified.

## 4. Operator and reconciliation

| Reconciler | Primary object and triggers | Authorized writes | Convergence |
| --- | --- | --- | --- |
| DNS zone | DNSZone, credential binding and backend status | Zone status and cleanup finalizer | Exact destination verified |
| DNS publication | DNSRecord, zone inventory, competing claims and backend children | Record status, cleanup finalizer and owned backend requests | Current set verified and obsolete targets gone |
| Existing backend | Scoped requests and external drift | Provider record sets, ownership evidence and backend status | Exact owned state or verified absence |

Run the first two in the DNS Application. Batch zone and claim reads. Index by domain suffix, explicit reference, external target and source UID. Requeue peers on conflict resolution. Watch status changes and deletions. Periodically recheck drift and refresh before expiry with jitter and bounded backoff. Missing or incompatible APIs, forbidden reads and stale status block dependent work only. Retry discovery for late installations.

Use one stable child name per source UID and target, derived from a digest of the UID, verified zone identity, domain and type. Protect full source and target identity in immutable metadata and verify it on every operation. List by source UID to recover all outstanding targets. Cross-namespace cleanup requires explicit reconciliation. Never rely on a cross-namespace owner reference.

| Observation | Authorized difference |
| --- | --- |
| Unique valid claim, request confirmed absent | Persist the record finalizer first. Create the scoped request only after rechecking the claim and binding |
| Same target, different answers | Conditionally patch the owned complete target set and await verification |
| Matching request | Await backend evidence. Write nothing when evidence and status are current |
| Competing claims or foreign ownership | Block contenders, preserve existing requests and require resolution. Backend exclusion must also protect against races |
| Domain edit or authorized move | Verify the new set before withdrawing obsolete owned targets. Both may be visible during the transition. Acknowledge only after cleanup |
| Record deleting | Withdraw all proven children for that UID. Keep the finalizer until external absence is verified |
| Zone deleting | Refuse new publications. Retain the binding for cleanup until no requests or claims depend on it. Never cascade record deletion |
| Incomplete inventory or uncertain ownership | Preserve requests and finalizers. Restore access or resolve identity before retrying |

Immediately before mutation re-read the source, binding, competing claims and child. Use resource versions and UID preconditions. On conflict, timeout or restart rediscover children and outstanding cleanup through backend evidence before replanning. A new source UID cannot inherit a predecessor's claims. No status snapshot substitutes for durable ownership. Test interruption after each write, including a second rename during cleanup and simultaneous removal of zone and record.

## 5. Delivery and authority

Follow the [distribution contract](../../distribution/README.md) and [ownership matrix](../OWNERSHIP.md). Keep proposed CRDs, typed checks, planning, operator and releases under `applications/dns/`. Select DNS optionally in the distribution and build the CLI and bundle together. Keep the backend API and derived children outside instance Git. No change to existing writers is proposed in this draft.

- The [catalog](../../configuration/catalog/schema.go) loads selected schemas. The [instance package](../../infrastructure/bootstrap/instance/) invokes DNS collection checks for offline validation and editor transactions. Flux syncs approved declarations. Authorized controllers reconstruct their own children directly from parent intent and withdraw them by UID.
- Separate zone administration and credential binding from record publication. Authorize the effective zone, name and type even for inferred destinations. Recheck grants when zones change. Admission must protect generated identities, live parent ownership, existing objects on updates and deletes, and DNS finalizers. A controller allowed to edit a parent can indirectly redirect its records.
- Give DNS a dedicated ServiceAccount with get/list/watch on its two kinds in `chomage-apps`, patch on status and narrowly admission-constrained finalizer patches on the objects. Allow read-only binding evidence and get/list/watch/create/patch/delete on scoped backend requests. Reserve backend status for the backend. No Git writer, general Secret reads or provider tokens for DNS.
- Bootstrap must approve grants and admission through the [platform inventory](../../integrations/flux/resources/platform.go). Existing observation and status grants are insufficient. Keep publication disabled until routing, credential custody and backend enforcement are established.

Retire records and verify cleanup before removing bindings, credentials, controllers or grants. If a controller disappears, restore it with its original ownership scope. Preserve the private checkout, encrypted Keys and independent provider access. After cluster loss, Kubernetes UIDs change. Require a verified recovery binding to surviving ownership evidence before resuming destructive sync. The exact recovery proof is part of backend selection.

The first implementation experiment should exercise a single existing zone and one A set through create, replacement, drift, conflict, interrupted deletion and recovery with an empty source inventory. A successful create alone is insufficient to select the backend.
