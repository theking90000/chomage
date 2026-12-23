# DNS

**Status** — Proposed optional Application. Nothing here ships today. The record and zone contracts are a first draft. Backend selection, credential delivery and external ownership evidence remain open.

## 1. Role and design decisions

Each DNSRecord requests one value. DNS groups declarations by resolved hosted zone, canonical domain and type, then maintains one complete record set per group. The DNS Application resolves the destination and requests publication through an existing DNS controller. Only that controller talks to the provider.

A direct backend resource would leave each caller responsible for routing, ownership conflicts and interpreting backend status. DNS centralizes those decisions. Core needs no DNS routing logic. Registration, delegation, hosted zone creation, cluster service discovery and recursive resolution stay outside this Application.

### Trace one declaration

With an approved zone for `example.org`, the entire publication is

```yaml
apiVersion: dns.chomage.dev/v1
kind: DNSRecord
metadata:
  name: named
spec:
  domain: www.example.org
  type: A
  value: 1.1.1.1
```

Flux syncs the declaration into `chomage-apps`. DNS selects the zone, checks the claim and derives one backend request. The backend maintains exactly `www.example.org. A 1.1.1.1` in that zone. DNS reports success after the backend verifies the set. This says nothing about delegation, cached answers or service health.

Changing `value` to `1.0.0.1` replaces the sole answer. To serve both, keep the first declaration and add a second one.

```yaml
apiVersion: dns.chomage.dev/v1
kind: DNSRecord
metadata:
  name: alternate
spec:
  domain: www.example.org
  type: A
  value: 1.0.0.1
```

DNS now requests one A set with targets `[1.0.0.1, 1.1.1.1]`. An AAAA declaration forms a separate group. Deleting `named` leaves `1.0.0.1`. Deleting the last contributor withdraws the owned A set. Losing access to the zone leaves the request intact and blocks verification. Neither event authorizes deleting the zone or unrelated records.

## 2. CRDs and validation

Both kinds are namespaced in `chomage-apps`, served and stored at `dns.chomage.dev/v1`, with required object specs and status subresources. Identity is group, kind and name. References are same-namespace names of a fixed kind. Use DNS-1035 labels up to 63 characters for resource names and references. Resolve live UIDs before acting. Reusing a name never transfers ownership.

### DNSRecord

Plural `dnsrecords`, CRD `dnsrecords.dns.chomage.dev`. Flux maintains handwritten specs. An authorized parent controller may instead maintain a child directly, with a reserved name and controller owner reference to its live UID. Admission separates those writers. Both paths have identical publication semantics. DNS alone writes status and its cleanup finalizer.

| Spec field | Wire type | Contract |
| --- | --- | --- |
| `domain` | string | Required full owner name, including the zone apex when appropriate |
| `type` | string | Required, immutable uppercase DNS mnemonic or `TYPE<number>` for an unrecognized type |
| `value` | string | Required data (RDATA) for exactly one record of the specified type |
| `zone` | string | Optional DNSZone name. Omit for automatic selection |

### Names and record data

Support every Internet-class resource record type through one API. Keep the type vocabulary open as [IANA assigns new types](https://www.iana.org/assignments/dns-parameters/dns-parameters.xhtml). Reject reserved codes, query-only types and protocol pseudo-records. Normalize to the numeric type before checking permissions, conflicts or backend support. Reject numeric aliases for known mnemonics. Use [RFC 3597](https://www.rfc-editor.org/rfc/rfc3597#section-5) generic data for unknown types, for example `TYPE65280` with YAML `value: '\# 2 abcd'`. Validate byte counts. Unknown types require explicit authorization and lossless backend support.

Use lowercase ASCII owner names without a trailing dot, 1–63 octets per label and at most 253 characters overall. Allow underscores in service and challenge labels and a wildcard only as the complete leftmost label. Zone names may contain underscores for delegated subzones but cannot contain wildcards. Evaluate wildcard authority separately.

Each string describes one RR. Use an established DNS library to parse exactly one RDATA value in DNS presentation format, independent of the selected zone. Require absolute domain names in RDATA. Reject extra records, directives and relative references. For TXT accept ordinary text as one literal character-string and use quoted DNS presentation for explicit segments. A leading double quote selects presentation syntax. Preserve case, whitespace, escapes and segment boundaries on round trip. Multiple segments of one TXT answer differ from multiple answers.

| Type | Domain | YAML `value` |
| --- | --- | --- |
| A | `www.example.org` | `1.1.1.1` |
| AAAA | `www.example.org` | `'2001:db8::1'` |
| CNAME | `docs.example.org` | `www.example.org.` |
| MX | `example.org` | `'10 mx.example.org.'` |
| SRV | `_sip._tcp.example.org` | `'10 20 5060 sip.example.org.'` |
| CAA | `example.org` | `'0 issue "letsencrypt.org"'` |
| TXT | `example.org` | `'"first segment" "second segment"'` |

Compare canonical wire data according to each type’s semantics. Fold case only for case-insensitive fields. For addresses check family with Go `net/netip` and reject scopes and IPv4-mapped IPv6. Deduplicate equivalent values across declarations and sort the canonical answers deterministically. Preserve submitted spelling in Git. Enforce set cardinality and cross-type constraints, including one CNAME target and no incompatible data at its owner. Leave TTL to the backend for the whole set.

### Concurrent contributions

Combine all authorized contributions, including handwritten and controller-derived records. Keep each UID independently even when values coincide. Two identical CNAME targets produce one answer. Two distinct targets give `ClaimConflict` on both declarations and preserve the last verified publication. Check incompatible types across the entire owner name in the same zone. Never merge foreign provider data. Each contributor can withdraw only its own requirement.

```yaml
apiVersion: dns.chomage.dev/v1
kind: DNSRecord
metadata:
  name: challenge-one
spec:
  domain: _acme-challenge.example.org
  type: TXT
  value: "illustrative-proof-one"
```

[ACME DNS-01](https://letsencrypt.org/docs/challenge-types/#dns-01-challenge) can require concurrent proofs for `example.org` and `*.example.org`. A second declaration with value `illustrative-proof-two` produces two separate TXT answers at the same owner. Deleting the first leaves only the second. If both require the same value it remains until both withdraw. Temporary records belong to the requesting controller and stay out of Git. That controller handles challenge expiry and propagation checks. DNS never follows a CNAME into another publication scope automatically.

### DNSZone

Plural `dnszones`, CRD `dnszones.dns.chomage.dev`. An administrator declares a reusable publication destination. Flux owns the spec. DNS owns status and protects the binding during cleanup. Removing this resource retires access to an existing zone. It never requests deletion of the hosted zone.

```yaml
apiVersion: dns.chomage.dev/v1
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
| `domain` | string | Required immutable zone apex, use the zone name rules above |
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

An explicit parent zone targets that zone only. It cannot change which servers are authoritative below a delegation. The grouping key is verified external zone identity, canonical owner name and type.

### Validation and status

Use structural schemas for required fields, patterns and field types, with admission rules for immutable fields. Reject unknown spec fields, nulls and empty strings. Typed checks on the complete proposed Git collection validate record data, Key compatibility, zone resolution and detectable incompatible claims. Permit removal of references and targets together. Offline checks cannot establish provider identity or see derived claims. Repeat checks against live resources regardless of Flux ordering. Incomplete inputs block the affected comparison.

| Status field | Wire type | Evidence |
| --- | --- | --- |
| `observedGeneration` | int64 | Latest generation evaluated, including failures |
| `conditions` | array of metav1.Condition keyed by type | One `Ready` condition with matching observed generation, stable reason, safe diagnostic and transition time |
| `zoneID` on DNSZone | string | Last verified opaque external identity, retained through failed reads to detect destination changes |
| `zone` on DNSRecord | object | Last verified binding with string `name`, `uid`, `zoneID` and int64 `generation`. Omit before first verification |
| `verifiedUntil` | RFC 3339 string | Expiry of positive backend evidence. Omit on failure |

Zone readiness requires a verified exact destination and usable backend configuration. Record readiness requires an exact owned set for this generation and verified retirement of previous contributions. Verify the complete current union and contributor identities before acknowledging any member. Use `Ready=False` for known blockers such as `ClaimConflict`, `KeyUnavailable` or `PendingPublication`, and `Unknown` for unreadable dependencies or expired evidence. Retained identity fields alone authorize nothing.

Readers require a live object, current generation and unexpired positive evidence. DNS also checks dependencies afresh before mutations. Bound record validity by zone and backend validity. Renew only on fresh verification near expiry. The backend must supply bounded evidence or support an explicit fresh check. A retained successful status cannot stay valid indefinitely after the controller stops.

## 3. Integration contracts

### Publication backend

First candidate to evaluate is [ExternalDNS with its CRD source](https://kubernetes-sigs.github.io/external-dns/latest/docs/sources/crd/). DNS would maintain a namespaced `externaldns.k8s.io/v1alpha1` DNSEndpoint in a restricted backend namespace. With both example A declarations, the derived spec is

```yaml
spec:
  endpoints:
    - dnsName: www.example.org
      recordType: A
      targets: ["1.0.0.1", "1.1.1.1"]
```

Check capabilities for the exact backend version, provider and zone. The [ExternalDNS source](https://kubernetes-sigs.github.io/external-dns/latest/docs/sources/crd/) requires configuration of managed types. Verify lossless translation and readback per type, including TXT quoting and segmentation. Keep backend ownership markers separate from user TXT data. Provider-managed SOA, delegation and DNSSEC data require explicit authority and backend support. Report `Ready=False` with `UnsupportedRecordType` for a known limitation or `Ready=Unknown` for unreadable capabilities. Preserve existing publications in both cases. Support for arbitrary types in the schema alone cannot establish backend coverage.

Route the request to exactly one writer constrained to the verified zone, managed types and stable ownership scope. A domain filter alone cannot distinguish two zones with the same apex. Exclude other sources and unrelated writers. Keep this translation internal so callers never need backend annotations or credentials.

**Selection gate.** The documented DNSEndpoint status exposes observed generation. That alone cannot establish publication or withdrawal. Before selecting a backend, demonstrate all of the following through its public contracts.

- Resolve and constrain the exact zone. Reject foreign sets, including identical answers. Protect incompatible records at the same name.
- Establish durable ownership per set and guard against stale updates and deletes. Demonstrate that missing source data or a lost cluster cannot cause mass pruning.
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

Run the first two in the DNS Application. Batch zone and claim reads. Index by domain suffix, explicit reference, external target and source UID. Requeue all peers at both old and new owners on any contribution or binding change, even when their own generations stay constant. Watch status changes and deletions. Periodically recheck drift and refresh before expiry with jitter and bounded backoff. Missing or incompatible APIs, forbidden reads and stale status block dependent work only. Retry discovery for late installations.

Reconcile once per verified zone identity, canonical owner and numeric type. Derive one backend child name from a digest of that tuple. Verify its full immutable identity and DNS ownership before each write. Store the contributing source UIDs and their individual canonical values as protected metadata on the same request, updated atomically with the desired union. Index this membership by UID to rediscover prior targets after moves or interruption. A shared request must survive any single contributor. Never give it a controller owner reference to a contributor.

Require a complete view of contributors. Preserve a member’s previous contribution during a move until the new target is verified. For a withdrawal, wait for the remaining union to be verified before forgetting the departing UID. Retain retiring UIDs in protected membership metadata until that acknowledgement, including across restart. Keep the last request discoverable through verified external deletion. Fail closed if membership or backend evidence is missing.

| Observation | Authorized difference |
| --- | --- |
| Valid nonempty union, request confirmed absent | Persist finalizers on all contributors first. Recheck membership and binding before creation |
| Same target, changed membership or answers | Conditionally patch membership and desired set together. Skip provider changes when the union is unchanged |
| Matching request | Await backend evidence. Write nothing when evidence and status are current |
| Incompatible claims or foreign ownership | Block contenders, preserve existing requests and require resolution. Backend exclusion must also protect against races |
| Domain edit or authorized move | Verify the new set before withdrawing obsolete owned targets. Both may be visible during the transition. Acknowledge only after cleanup |
| Record deleting | Recompute each affected set without that UID. Withdraw the owned set only when no contributors remain. Release the finalizer after verified remaining membership and answers or verified absence |
| Zone deleting | Refuse new publications. Retain the binding for cleanup until no requests or claims depend on it. Never cascade record deletion |
| Incomplete inventory or uncertain ownership | Preserve requests and finalizers. Restore access or resolve identity before retrying |

Immediately before mutation re-read all contributors, binding, competing claims and child. Use resource versions and UID preconditions. On conflict, timeout or restart rediscover children and outstanding cleanup through backend evidence before replanning. A new source UID cannot inherit a predecessor's claims. No status snapshot substitutes for durable ownership. Test interruption after each write, including a second rename during cleanup and simultaneous removal of zone and record.

## 5. Delivery and authority

Follow the [distribution contract](../../distribution/README.md) and [ownership matrix](../OWNERSHIP.md). Keep proposed CRDs, typed checks, planning, operator and releases under `applications/dns/`. Select DNS optionally in the distribution and build the CLI and bundle together. Keep the backend API and derived children outside instance Git. No change to existing writers is proposed in this draft.

- The [catalog](../../configuration/catalog/schema.go) loads selected schemas. The [instance package](../../infrastructure/bootstrap/instance/) invokes DNS collection checks for offline validation and editor transactions. Flux syncs approved declarations. Authorized controllers reconstruct their own children directly from parent intent and withdraw them by UID.
- Separate zone administration and credential binding from record publication. Authorize the effective zone, name and type even for inferred destinations. Restrict proof writers to TXT contributions at approved challenge names. Treat this as certificate issuance authority. A grant to add an address can redirect traffic even when other answers remain. Restrict who can contribute to sensitive names through policy. Recheck grants when zones change. Admission must protect generated identities, live parent ownership, existing objects on updates and deletes, and DNS finalizers. A controller allowed to edit a parent can indirectly redirect its records.
- Give DNS a dedicated ServiceAccount with get/list/watch on its two kinds in `chomage-apps`, patch on status and narrowly admission-constrained finalizer patches on the objects. Allow read-only binding evidence and get/list/watch/create/patch/delete on scoped backend requests. Reserve backend status for the backend. No Git writer, general Secret reads or provider tokens for DNS.
- Bootstrap must approve grants and admission through the [platform inventory](../../integrations/flux/resources/platform.go). Existing observation and status grants are insufficient. Keep publication disabled until routing, credential custody and backend enforcement are established.

Retire records and verify cleanup before removing bindings, credentials, controllers or grants. If a controller disappears, restore it with its original ownership scope. Preserve the private checkout, encrypted Keys and independent provider access. After cluster loss, Kubernetes UIDs change. Require a verified recovery binding to surviving ownership evidence before resuming destructive sync. The exact recovery proof is part of backend selection.

The first implementation experiment should exercise a single existing zone and one A set through create, replacement, drift, conflict, interrupted deletion and recovery with an empty source inventory. Also require simultaneous DNS-01 contributions, identical proofs, removal during restart, preservation of unrelated TXT data, CNAME conflicts and lossless round trips for structured and unknown types. Record unsupported combinations explicitly when comparing backends.
