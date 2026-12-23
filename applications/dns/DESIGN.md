# DNS

The [DNS controller](operator/) reconciles A, AAAA, TXT, CNAME and SRV sets through the [ExternalDNS provider interface](operator/webhook/). The [verification checks](VERIFICATION.md) cover the pinned executable with its in-memory provider. Live provider and cluster verification remain outstanding.

The [user guide](docs/README.md) defines the intended behavior. For [DNS implementation #77](https://github.com/theking90000/chomage/issues/77), verify these outcomes before claiming delivery.

| Public outcome | Dependency | Acceptance check |
| --- | --- | --- |
| Declare A, AAAA, CNAME, TXT and SRV records | The provider must support the requested types. | Admit the [record examples](docs/resources/dns-record.md), reject conflicting aliases and preserve TXT segments and SRV fields through changes and withdrawal. |
| Publish and maintain each set | A restricted writer needs fresh, complete provider observations and exclusive authority. | Verify the exact owned set, repair drift and expire readiness when verification stops. |
| Remove one contribution or recover after interruption | Recovery requires the original installation identity, complete declarations and exclusive writer access. | Preserve other answers, verify final absence and prove that an incomplete restore cannot trigger deletion. |

## 1. Role and design decisions

Each DNSRecord requests one value. DNS groups declarations by selected DNSZone UID, canonical domain and type. Each record gets a proposal for the complete record set. These are candidate bindings. Creating a DNSEndpoint also requires verification of the exact external identity and every contributor. Only ExternalDNS calls the provider.

A direct backend resource would leave each caller responsible for routing, ownership conflicts and interpreting backend status. DNS centralizes those decisions. Core needs no DNS routing logic. Registration, delegation, hosted zone creation, cluster service discovery and recursive resolution stay outside this Application.

### Trace one declaration

With a declared zone for `example.org`, one request is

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

Flux syncs the declaration into `chomage-apps`. DNS selects the zone, checks the claim and reports `status.proposal.targets: ["1.1.1.1"]`. Once protected, the contribution enters the zone’s DNSEndpoint. Readiness requires fresh evidence of the provider’s exact owned set. Delegation, cached answers and service health are separate questions.

Changing `value` to `1.0.0.1` replaces the sole answer. To publish both, keep the first declaration and add a second one.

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

DNS maintains one A set with targets `[1.0.0.1, 1.1.1.1]`. An AAAA declaration forms a separate group. Deleting `named` leaves `1.0.0.1`. Last removal requires verified provider absence. Deleting the zone or unrelated records is never authorized.

## 2. CRDs and validation

Both kinds are namespaced in `chomage-apps`, served and stored at `dns.chomage.dev/v1`, with required object specs and status subresources. Identity is group, kind and name. References are same-namespace names of a fixed kind. Use DNS-1035 labels up to 63 characters for resource names and references. Resolve live UIDs before acting. Reusing a name never transfers ownership.

### DNSRecord

Plural `dnsrecords`, CRD `dnsrecords.dns.chomage.dev`. Flux maintains handwritten specs. Only the isolated DNS controller writes status. Controller-derived contributions and cleanup finalizers require independent admission that protects the live parent UID and allowed field changes.

| Spec field | Wire type | Contract |
| --- | --- | --- |
| `domain` | string | Required full owner name, including the zone apex when appropriate |
| `type` | string | Required immutable `A`, `AAAA`, `CNAME`, `TXT` or `SRV` |
| `value` | string | Required data (RDATA) for exactly one record of the specified type |
| `zone` | string | Optional DNSZone name. Omit for automatic selection |

### Names and record data

The chart schemas admit lowercase ASCII names without a trailing dot, 1–63 octets per label and at most 253 characters overall. The planner also checks that the type-specific marker fits. The two supported address families use Go `net/netip`. Reject scopes, family mismatches and IPv4-mapped IPv6. Deduplicate equivalent values across declarations and sort the canonical answers deterministically. Preserve submitted spelling in Git. Leave TTL to ExternalDNS for the whole set.

Reject wildcards. Require absolute domain names in CNAME and SRV data and allow service and protocol labels in SRV owners. Each type needs a verified round trip through creation, change and withdrawal. For TXT preserve explicit segments, whitespace and content, distinguishing multiple segments of one answer from multiple answers. See the [provider checks](VERIFICATION.md).

### Concurrent contributions

Combine all declarations in each candidate set. An invalid contributor blocks its peers. Authorize handwritten and controller-derived claims independently. Keep each UID independently even when values coincide. Distinct address targets form a union. Flag two distinct CNAME targets as a conflict and preserve the last verified publication. Check incompatible types across the entire owner name in the same zone. Never merge foreign provider data. Each contributor can withdraw only its own requirement.

### DNSZone

Plural `dnszones`, CRD `dnszones.dns.chomage.dev`. An administrator declares a reusable publication destination. Flux owns the spec. DNS owns status. Binding protection during cleanup requires the additional authority below. Removing this resource withdraws the binding. It never requests deletion of the hosted zone.

```yaml
apiVersion: dns.chomage.dev/v1
kind: DNSZone
metadata:
  name: example
spec:
  domain: example.org
  provider: webhook
  key: opaque-example-dns
```

| Spec field | Wire type | Contract |
| --- | --- | --- |
| `domain` | string | Required immutable zone apex, use the zone name rules above |
| `provider` | string | Required immutable provider identifier. Backend availability is a separate check. |
| `key` | string | Required name of the intended opaque Key. No lookup or decryption authority |
| `zoneID` | string | Optional immutable provider identifier when exact apex lookup alone is ambiguous. Verify the apex even when supplied |

Provider selection is data. The reconciler has no provider list. A provider identifier selects neither executable code nor an arbitrary network endpoint. Only an independently authorized backend can establish support for a provider and record type.

Before publication, require one verified external zone identity including provider, account and hosted zone ID. Reject duplicate bindings to that identity. A credential rotation must resolve to the same destination. A change of destination requires a new binding. Keep the old credential usable through cleanup.

A Key already has an independent rotation and recovery lifecycle. A DNSCreds object pointing at the same Key would add no decision. Revisit a separate account resource if multiple zones need to share independently managed provider settings.

### Zone resolution

1. Read the complete declared zone inventory. Match the exact apex or a suffix beginning at a label boundary. `badexample.org` never matches `example.org`. Do not infer a registrable domain or search every zone accessible to a credential.
2. With `spec.zone`, require that exact matching zone and authorization for it. Never fall back. Otherwise keep only matches with the most labels. For `www.eu.example.org`, prefer `eu.example.org` over `example.org`.
3. No match gives `ZoneNotFound`. A tie gives `AmbiguousZone` and requires an explicit name. Include pending and terminating zones in selection. Check readiness and authorization **after** selection so a broken child zone cannot redirect writes to its parent.
4. Recompute on inventory changes. Block any inferred change of an established destination. Require an explicit selection to move it. A recreated binding also requires fresh identity verification. Never infer cleanup authority from the new match.

An explicit parent zone targets that zone only. It cannot change which servers are authoritative below a delegation. The grouping key is verified external zone identity, canonical owner name and type.

### Validation and status

Use structural schemas for required fields, patterns and field types, with admission rules for immutable fields. Generic CLI validation reports deferred schemas when they are unavailable. The editor uses established definitions. Neither imports DNS. The DNS controller reads both complete inventories on each pass and checks record data, selection, competing claims, the external binding and provider observations. It patches status only when changed, testing UID and resource version. A failed inventory gives `Unknown` on readable peers. A failed patch requires a new observation.

Current status includes `observedGeneration`, `conditions` and, on valid records, a `proposal` with the selected zone name, UID, generation, contributor count and targets. Proposals grant no authority.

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

### ExternalDNS

The [Containerfile](Containerfile) packages the pinned ExternalDNS executable. The [operator](operator/writer.go) starts it in [webhook server mode](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/controller/execute.go) on loopback. DNS reads the complete provider inventory, verifies ownership and sends explicit changes through ExternalDNS. Provider selection, normalization and provider API calls belong to ExternalDNS.

DNS maintains the spec and protected membership of each namespaced `externaldns.k8s.io/v1alpha1` DNSEndpoint. The operator reads these objects itself. The webhook server has no autonomous polling loop. With both example A declarations the derived spec is

```yaml
spec:
  endpoints:
    - dnsName: www.example.org
      recordType: A
      targets: ["1.0.0.1", "1.1.1.1"]
```

Translate canonical values to the target syntax of the pinned release. Each distinct answer contributes one target. Never expose provider flags or registry annotations in DNSRecord.

The [provider process](operator/webhook/process.go) receives its provider, domain and zone filters as fixed arguments. DNS checks each adjusted endpoint before submitting a change.

### Writer scope and ownership

Run one ExternalDNS process at a time in the isolated DNS Pod. Reserve the managed sets and markers for one writer. ExternalDNS has no portable atomic compare-and-swap operation. A competing writer can invalidate a comparison between the final read and the provider write.

Use the format of the [TXT registry](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/docs/registry/txt.md) with a stable, unique owner ID derived from a recoverable installation identity and verified zone identity. Preserve an installation UUIDv4 in the Application’s Git values. [Derive](operator/evidence/zone.go) the owner ID and source namespace from that UUID, provider, account, zone ID and exact apex. Keep the namespace distinct from both declarations and workloads. Reserve `_chomage-%{record_type}.` for registry markers and reject wildcard names. Never adopt foreign sets, even if answers match. The [CRD registry](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/docs/registry/crd.md) relies on cluster state and misses external drift.

Withdrawal requires an explicitly emptied owned source. DNS sends only the affected answer set and marker to ExternalDNS. A failed inventory read, missing namespace or unverified replacement cannot authorize a deletion. Reconstruct missing sources only when every surviving marker and answer matches the current authorized declarations.

### Evidence required before enabling publication

`DNSEndpoint.status.observedGeneration` acknowledges observation only. Neither endpoint deletion nor a public DNS lookup proves provider-side cleanup. Never renew `verifiedUntil` from these signals alone.

The DNS controller reads the selected provider through ExternalDNS. An explicit withdrawal requires both answers and marker to be absent. A partial source list, unexpected marker, changed observation or expired result blocks verification.

ExternalDNS owns provider-specific retries. DNS checks the observed revision before each submission and re-observes after any result. A partially applied change that leaves unmatched answers or markers blocks automatic cleanup.

### Credential custody

Generic delivery projects approved [opaque Keys](../../docs/resources/core/key.md) as entries named after each Key in the read-only `dns-credentials` Secret in the isolated workload namespace. The chart mounts it at `/var/run/dns/credentials`. The operator never requests Secrets from Kubernetes. Each [Key](docs/resources/dns-zone.md) specifies the approved provider, account, hosted zone, apex and ExternalDNS environment. Only the selected environment is passed to the child process. The operator suppresses its output and rechecks the credential before publication.

ExternalDNS has no common account or hosted-zone discovery API. The approved Key supplies those identities. Require zone-scoped access and check the returned record names against the apex. Persist `status.ownerID` on the zone to reject identity changes during rotation. A successful provider read cannot independently attest the account ID.

## 4. Operator and reconciliation

The [operator](operator/operator.go) builds the [plan](operator/plan/plan.go), verifies the writer binding, [lists the sources](operator/sources.go) and checks provider observations. [Compare](operator/plan/lifecycle.go) selects conditional changes. A complete source inventory links zones during moves. Independent bindings expire separately. Compare the full provider, account and zone identity before declaring a duplicate.

| Reconciler | Primary object and triggers | Authorized writes | Convergence |
| --- | --- | --- | --- |
| DNS zone | DNSZone, mounted credential and provider inventory | Zone status, cleanup finalizer and protected source namespace | Approved identity pinned and provider readable |
| DNS publication | DNSRecord, zone inventory, competing claims and backend children | Record status, cleanup finalizer and owned backend requests | Current set verified and obsolete targets gone |
| ExternalDNS | Explicit changes sent to its local webhook server | Provider records and TXT ownership markers | DNS verifies the next provider read against the scoped requests |

DNS polls both inventories, including status and deletion changes, and recomputes affected peers at previous and current destinations. Recheck drift and refresh before expiry. Retry missing APIs and failed observations on a fresh pass.

Reconcile once per verified zone identity, canonical owner and uppercase record type. Derive one backend child name from a digest of that tuple. Verify its full immutable identity and DNS ownership before each write. Store the contributing source UIDs and their individual canonical values in the protected `dns.chomage.dev/source` annotation, updated atomically with the desired union. Index this membership by UID to rediscover prior targets after moves or interruption. A shared request must survive any single contributor. Never give it a controller owner reference to a contributor.

Require a complete view of contributors. Preserve a member’s previous contribution during a move until the new target is verified. For a withdrawal, wait for the remaining union to be verified before forgetting the departing UID. Retain retiring UIDs in protected membership metadata until that acknowledgement, including across restart. For the last contributor, conditionally set `spec.endpoints: []` on the owned DNSEndpoint. Retain its identity and retiring UIDs while ExternalDNS reconciles the empty list. Delete the child only after verified external absence and a fresh check for new contributors. Verify the entire empty-list lifecycle against the provider before enabling withdrawals. Fail closed if membership or backend evidence is missing.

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

Publish the [independent module](go.mod), controller image and [chart](chart/) via the local [release inputs](release.json). Select `charts/dns` for isolated installation. Keep DNS out of the platform distribution. Publishing or approving the Registry alone starts nothing.

- [Registry delegation](https://github.com/theking90000/chomage/issues/71) restricts `dns.chomage.dev` to that exact package path. Flux syncs both [public CRDs](chart/crds/) from the release digest. Keep the pinned [upstream definition](chart/upstream/) outside that directory. [Upstream approval](https://github.com/theking90000/chomage/issues/75) requires an explicit Application chart digest and must verify identity, establishment, upgrade and retention independently. Installation must not give ordinary sync access to the writer’s namespace.
- Allow the isolated account to read the public declarations in `chomage-apps`, patch status and finalizers, get and create owned source namespaces and list, get, create, patch and delete owned DNSEndpoints there. Keep unrelated source writes and Secret access outside these grants. Retain source namespaces on withdrawal.
- The chart assumes generic credential projection into the isolated workload. The current [standalone credential consumer](../../integrations/flux/delivery/credentials.md) receives a single file in a separate Pod. It cannot provide this mount.
- Before enabling provider writes, verify single-writer access and [provider behavior](VERIFICATION.md). Withdraw records and verify cleanup before removing the Application or its credentials.
