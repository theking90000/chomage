# DNS

The [DNS controller](operator/) groups A, AAAA, TXT, CNAME and SRV contributions into DNSEndpoints. ExternalDNS owns publication and withdrawal. The [verification checks](VERIFICATION.md) describe what has been exercised locally and what still blocks publication.

The [user guide](docs/README.md) defines the intended behavior. For [DNS implementation #77](https://github.com/theking90000/chomage/issues/77), verify these outcomes before claiming delivery.

| Public outcome | Dependency | Acceptance check |
| --- | --- | --- |
| Declare A, AAAA, CNAME, TXT and SRV records | The provider must support the requested types. | Admit the [record examples](docs/resources/dns-record.md), reject conflicting aliases and preserve TXT segments and SRV fields through changes and withdrawal. |
| Publish and maintain each set | A restricted writer needs fresh, complete provider observations and exclusive authority. | Verify the exact owned set, repair drift and expire readiness when verification stops. |
| Remove one contribution or recover after interruption | Recovery requires the original installation identity, complete declarations and exclusive writer access. | Preserve other answers, verify final absence and prove that an incomplete restore cannot trigger deletion. |

## 1. Role and design decisions

Each DNSRecord requests one value. DNS groups declarations by selected DNSZone UID, canonical domain and type. Each record gets a proposal for the complete record set. These are candidate bindings. Creating a DNSEndpoint also requires verification of the exact external identity and every contributor. Only ExternalDNS changes provider records. The verifier uses the upstream provider library for reads.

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

Flux syncs the declaration into the configured declaration namespace. DNS selects the zone, checks the claim and reports `status.proposal.targets: ["1.1.1.1"]`. Once protected, the contribution enters the zone’s DNSEndpoint. Readiness requires fresh evidence of the provider’s exact owned set. Delegation, cached answers and service health are separate questions.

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

Both kinds are namespaced in the namespace configured by `declarationNamespace`, served and stored at `dns.chomage.dev/v1`, with required object specs and status subresources. Identity is group, kind and name. References are same-namespace names of a fixed kind. Use DNS-1035 labels up to 63 characters for resource names and references. Resolve live UIDs before acting. Reusing a name never transfers ownership.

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

Use the [CRD source](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/docs/sources/crd.md) exclusively. DNS owns each namespaced `externaldns.k8s.io/v1alpha1` DNSEndpoint’s spec and protected membership. ExternalDNS reads the children and updates their status. With both example A declarations the derived spec is

```yaml
spec:
  endpoints:
    - dnsName: www.example.org
      recordType: A
      targets: ["1.0.0.1", "1.1.1.1"]
```

Translate canonical values to the target syntax of the pinned release. Each distinct answer contributes one target. Never expose provider flags or registry annotations in DNSRecord.

### Writer scope and ownership

Each verified binding requires one writer using the [pinned image](chart/Chart.yaml). Scope its CRD source to the dedicated, pre-existing namespace with `--source=crd` and `--namespace`. Set `--provider` and `--domain-filter` from the binding. Include `--zone-id-filter` when the declaration supplies a zone ID. Limit managed types to those verified for that provider.

Use `--registry=txt` for the [TXT registry](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/docs/registry/txt.md). Set `--txt-owner-id` to a stable identifier derived from a recoverable installation identity and verified zone identity. Preserve an installation UUIDv4 in the Application’s Git values. [Derive](operator/evidence/zone.go) the owner ID and source namespace from that UUID, provider, account, zone ID and exact apex. Keep the namespace distinct from both declarations and workloads. Reserve `_chomage-%{record_type}.` for registry markers and reject wildcard names. Never adopt foreign sets, even if answers match. The [CRD registry](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/docs/registry/crd.md) relies on cluster state and misses external drift.

With `--policy=sync`, ExternalDNS withdraws owned answers and markers when DNS empties a protected source. An incomplete source can also cause deletion. Keep the writer stopped during recovery until the complete inventory and ownership have been verified.

### Verification

`DNSEndpoint.status.observedGeneration` acknowledges a source read. Provider verification must cover the exact owned answers and TXT marker, or the absence of both, for the current source UID and revision. A lookup or a deleted child cannot establish ownership or cleanup.

The operator reconciles one [Job](operator/publication.go) named `external-dns` in each source namespace. When a child is missing, a read-only check allows reconstruction only for absent sets or exact owned answers. An unexpected surviving ownership marker blocks recovery. For a complete source, an init container checks ownership and re-lists the source revisions. The next init container runs the pinned ExternalDNS image with `--once`. The final container reads the provider through [ExternalDNS’s provider factory](operator/evidence/provider.go) and verifies the answers, marker owner and source label or the absence of both answers and marker.

The operator checks Job completion, workload inputs and a digest covering the zone UID, generation and source revisions. Evidence expires after one minute. Failed, changed or expired Jobs require a fresh pass. Kubernetes removes finished Jobs after three minutes. The [verification notes](VERIFICATION.md) describe the checks still outstanding under [#76](https://github.com/theking90000/chomage/issues/76).

### Credential custody

The approved source namespace must contain the `external-dns` ServiceAccount and a Secret named after the [Key](../../docs/resources/core/key.md). The Job receives the approved provider environment through `envFrom`. Only the writer Pod, including its read-only checks, receives those values. Restrict delivery to provider configuration and credentials. Exclude overrides of the executable, source, registry, filters and policy.

ExternalDNS has no portable account or zone discovery interface. The implementation uses the stable DNSZone name as the logical account scope and the explicit zone ID or unique apex as the zone scope. Approval must bind those inputs to one hosted zone and exclude other writers. The verifier cannot independently attest the account ID or distinguish a provider returning an inaccessible zone as an empty inventory. A credential change requires approval for the same account and zone. It preserves the namespace and registry owner.

## 4. Operator and reconciliation

The [operator](operator/operator.go) builds the [plan](operator/plan/plan.go), verifies the writer binding, [lists the sources](operator/sources.go) and checks provider observations. [Compare](operator/plan/lifecycle.go) selects conditional changes. A complete source inventory links zones during moves. Independent bindings expire separately. Compare the full provider, account and zone identity before declaring a duplicate.

| Reconciler | Primary object and triggers | Authorized writes | Convergence |
| --- | --- | --- | --- |
| DNS zone | DNSZone, verified binding and provider inventory | Zone status and cleanup finalizer | Approved identity pinned and provider readable |
| DNS publication | DNSRecord, zone inventory, competing claims and backend children | Record status, cleanup finalizer and owned backend requests | Current set verified and obsolete targets gone |
| ExternalDNS | Protected DNSEndpoints in the dedicated source namespace | Provider records and TXT ownership markers | DNS verifies the next provider read against the scoped requests |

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
- The standalone module imports no other Chomage package. Helm renders the controller Deployment with a projected ServiceAccount token and the CA from `kube-root-ca.crt`. The operator lists DNSZones and DNSRecords and patches their status in the configured declaration namespace.
- With verified evidence and approved access, the operator also patches finalizers on those declarations and lists, gets, creates, patches and deletes DNSEndpoints in the provisioned source namespace. ExternalDNS needs discovery, list and watch access for that source and permission to update its status.
- The operator gets, creates and deletes `batch/v1` Jobs in the source namespace. Authorization to create a Job requires admission limits on its image, arguments, ServiceAccount and Secret references. DNS makes no Namespace, Secret, Key or RBAC API calls. Namespace provisioning, identities and enforcement of these limits belong to the [general permission model](https://github.com/theking90000/chomage/issues/90).
