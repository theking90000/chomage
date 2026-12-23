# DNS

**Status** — The optional [DNS chart](chart/) supplies declaration checks and status for A, AAAA, TXT, CNAME and SRV sets across provider identifiers. The product does not publish DNS records. The [read-only verification harness](VERIFICATION.md) and [lifecycle comparison](plan/lifecycle.go) exercise prerequisites for future publication. Restricted credential delivery, enforceable ownership during writes, safe source recovery and live lifecycle evidence remain open.

The [user guide](docs/README.md) defines the intended behavior. For [DNS implementation #77](https://github.com/theking90000/chomage/issues/77), verify these outcomes before claiming delivery.

| Public outcome | Current gap | Acceptance check |
| --- | --- | --- |
| Declare A, AAAA, CNAME, TXT and SRV records | All five types are admitted and planned. Provider round trips remain unverified. | Admit the [record examples](docs/resources/dns-record.md), reject conflicting aliases and preserve TXT segments and SRV fields through changes and withdrawal. |
| Publish and maintain each set | The controller reports proposals. It has no credential binding, writer or live provider evidence. | Verify the exact owned set, repair drift and expire readiness when verification stops. |
| Remove one contribution or recover after interruption | The lifecycle comparison runs offline. | Preserve other answers, verify final absence and prove that an incomplete restore cannot trigger deletion. |

## 1. Role and design decisions

Each DNSRecord requests one value. DNS groups declarations by selected DNSZone UID, canonical domain and type. Each record gets a proposal for the complete record set. These are candidate bindings. Creating a DNSEndpoint would additionally require verification of the exact external identity and every contributor. ExternalDNS would be the only reconciler of provider records and ownership markers.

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

Flux syncs the declaration into `chomage-apps`. DNS selects the zone, checks the claim and reports `status.proposal.targets: ["1.1.1.1"]` with `Ready=False`. Even a future verified publication could attest only to the provider’s owned set. Delegation, cached answers and service health are separate questions.

Changing `value` to `1.0.0.1` replaces the sole proposed answer. To propose both, keep the first declaration and add a second one.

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

DNS proposes one A set with targets `[1.0.0.1, 1.1.1.1]`. An AAAA declaration forms a separate group. Deleting `named` leaves `1.0.0.1`. Withdrawing a real set on last removal would require verified provider absence. Deleting the zone or unrelated records is never authorized.

## 2. CRDs and validation

Both kinds are namespaced in `chomage-apps`, served and stored at `dns.chomage.dev/v1`, with required object specs and status subresources. Identity is group, kind and name. References are same-namespace names of a fixed kind. Use DNS-1035 labels up to 63 characters for resource names and references. Resolve live UIDs before acting. Reusing a name never transfers ownership.

### DNSRecord

Plural `dnsrecords`, CRD `dnsrecords.dns.chomage.dev`. Flux maintains handwritten specs. Only the isolated DNS controller writes status. Controller-derived contributions and cleanup finalizers require independent admission that protects the live parent UID and allowed field changes. They remain disabled.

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

Combine all declarations in each candidate set. An invalid contributor blocks its peers. Future publication must also authorize handwritten and controller-derived claims independently. Keep each UID independently even when values coincide. Distinct address targets form a union. Flag two distinct CNAME targets as a conflict and preserve the last verified publication. Check incompatible types across the entire owner name in the same zone. Never merge foreign provider data. Each contributor can withdraw only its own requirement.

### DNSZone

Plural `dnszones`, CRD `dnszones.dns.chomage.dev`. An administrator declares a reusable publication destination. Flux owns the spec. DNS owns status. Binding protection during cleanup requires the additional authority below. Removing this resource withdraws the proposed binding. It never requests deletion of the hosted zone.

```yaml
apiVersion: dns.chomage.dev/v1
kind: DNSZone
metadata:
  name: example
spec:
  domain: example.org
  provider: cloudflare
  key: opaque-example-dns
```

| Spec field | Wire type | Contract |
| --- | --- | --- |
| `domain` | string | Required immutable zone apex, use the zone name rules above |
| `provider` | string | Required immutable provider identifier. Backend availability is a separate check. |
| `key` | string | Required name of the intended opaque Key. No lookup or decryption authority |
| `zoneID` | string | Optional immutable provider identifier when exact apex lookup alone is ambiguous. Verify the apex even when supplied |

Provider selection is data. The reconciler has no provider list. A provider identifier selects neither executable code nor an arbitrary network endpoint. Only an independently authorized backend can establish support for a provider and record type. The standalone Cloudflare diagnostic is separate from the controller.

Before publication, require one verified external zone identity including provider, account and hosted zone ID. Reject duplicate bindings to that identity. A credential rotation must resolve to the same destination. A change of destination requires a new binding. Keep the old credential usable through cleanup.

A Key already has an independent rotation and recovery lifecycle. A DNSCreds object pointing at the same Key would add no decision. Revisit a separate account resource if multiple zones need to share independently managed provider settings.

### Zone resolution

1. Read the complete declared zone inventory. Match the exact apex or a suffix beginning at a label boundary. `badexample.org` never matches `example.org`. Do not infer a registrable domain or search every zone accessible to a credential.
2. With `spec.zone`, require that exact matching zone and authorization for it. Never fall back. Otherwise keep only matches with the most labels. For `www.eu.example.org`, prefer `eu.example.org` over `example.org`.
3. No match gives `ZoneNotFound`. A tie gives `AmbiguousZone` and requires an explicit name. Include pending and terminating zones in selection. Check readiness and authorization **after** selection so a broken child zone cannot redirect writes to its parent.
4. Recompute on inventory changes. The preview recalculates the proposed destination. A future writer must freeze any inferred change of an established destination with `ZoneChanged`. Require an explicit selection to move it. A recreated binding also requires fresh identity verification. Never infer cleanup authority from the new match.

An explicit parent zone targets that zone only. It cannot change which servers are authoritative below a delegation. The grouping key is verified external zone identity, canonical owner name and type.

### Validation and status

Use structural schemas for required fields, patterns and field types, with admission rules for immutable fields. Generic CLI validation reports deferred schemas when they are unavailable. The editor uses established definitions. Neither imports DNS. The DNS controller reads both complete inventories every 15 seconds and checks record data, selection and competing claims. It cannot verify Key compatibility or provider identity. It patches status only when changed, testing UID and resource version. A failed inventory gives `Unknown` on readable peers. A failed patch requires a new observation.

Current status includes `observedGeneration`, `conditions` and, on valid records, a `proposal` with the selected zone name, UID, generation, contributor count and targets. Proposals grant no authority. The additional verified fields and readiness rules below are requirements for a future publishing release.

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

The chart packages the upstream definition and records the image pin. No backend workload runs in this version. The proposed publication contract follows.

Use the [CRD source](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/docs/sources/crd.md) exclusively. DNS owns the spec and protected membership metadata of each namespaced `externaldns.k8s.io/v1alpha1` DNSEndpoint. ExternalDNS reads these children and writes their status. With both example A declarations the derived spec is

```yaml
spec:
  endpoints:
    - dnsName: www.example.org
      recordType: A
      targets: ["1.0.0.1", "1.1.1.1"]
```

Translate canonical values to the target syntax of the pinned release. Each distinct answer contributes one target. Never expose provider flags or registry annotations in DNSRecord.

The [pinned flag profile](VERIFICATION.md#scope-of-the-candidate) sets A and AAAA explicitly. Recognition of other mnemonics by ExternalDNS establishes no publication guarantee.

### Writer scope and ownership

Give each verified zone binding a dedicated ExternalDNS writer and restricted source namespace. For the [Cloudflare profile](VERIFICATION.md#scope-of-the-candidate), limit the token to the one zone and require both zone ID and domain filters. Permit only A and AAAA plus registry markers. Keep credentials and configuration with the writer across cleanup.

Use the [TXT registry](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/docs/registry/txt.md) with a stable, unique `--txt-owner-id` derived from a recoverable installation identity and verified zone identity. Preserve an installation UUIDv4 in the Application’s Git values. [Derive](evidence/zone.go) the owner ID and source namespace from that UUID, provider, account, zone ID and exact apex. Keep the namespace distinct from both declarations and workloads. Reserve `_chomage-%{record_type}.` for registry markers and reject wildcard names. Never adopt foreign sets, even if answers match. The [CRD registry](https://github.com/kubernetes-sigs/external-dns/blob/v0.23.0/docs/registry/crd.md) relies on cluster state and misses external drift.

Withdrawal requires `--policy=sync`. An empty source under that policy can authorize removal of owned records. Keep the writer stopped during recovery until complete source reconstruction and ownership verification. A failed inventory read, missing namespace or unverified replacement must never be treated as intentional withdrawal.

### Evidence required before enabling publication

`DNSEndpoint.status.observedGeneration` acknowledges observation only. Neither endpoint deletion nor a public DNS lookup proves provider-side cleanup. Never renew `verifiedUntil` from these signals alone.

The Cloudflare [standalone checker](cmd/verify/) uses a separate read-only token. It compares two bounded reads of the complete zone with the reconstructed sets and exact TXT owner and source labels. An explicit withdrawal requires both answers and marker to be absent. A fresh process can [compare a recovered namespace](VERIFICATION.md#recovery-gate-and-remaining-blockers) with the same intent and provider state. A partial list, unexpected marker, changed observation or expired result blocks verification.

These checks are diagnostic. The pinned source accepts `spec.endpoints: []`, but sync also interprets omissions from a partial inventory as withdrawals. The adapter can retry individual writes without checking the current marker. Enabling publication requires a protected complete source on every pass, exclusive writer authority, conditional provider changes or equivalent exclusion and live evidence of safe withdrawal. DNS would also need a trusted, current observation bound to the exact approved inputs. Keep provider credentials out of the DNS reconciler. ExternalDNS remains the only prospective writer.

### Credential custody

The [Key](../../docs/resources/core/key.md) contract supplies `spec.type` and encrypted `spec.encrypted`. A supported DNS credential profile and a restricted delivery mechanism are prerequisites. Do not assume arbitrary Keys can already be mounted. Only the approved credential owner may materialize a scoped Secret for the selected backend identity. DNS needs a non-secret binding result, including Key UID and revision, with no plaintext or general Secret access. A missing, replaced or unreadable Key invalidates readiness until reverified.

## 4. Operator and reconciliation

The deployed [operator](operator/operator.go) only reports the [plan](plan/plan.go). The following table and cleanup rules describe the conditions needed for **future publication**. [Compare](plan/lifecycle.go) evaluates conditional differences from a complete, verified, revision-bound snapshot. No running component constructs this input or applies these differences. A complete source inventory links zones during moves. Independent bindings expire separately. Compare the full provider, account and zone identity before declaring a duplicate.

| Reconciler | Primary object and triggers | Authorized writes | Convergence |
| --- | --- | --- | --- |
| DNS zone | DNSZone, credential binding and backend status | Zone status and cleanup finalizer | Exact destination verified |
| DNS publication | DNSRecord, zone inventory, competing claims and backend children | Record status, cleanup finalizer and owned backend requests | Current set verified and obsolete targets gone |
| ExternalDNS | Scoped DNSEndpoints and provider drift | Provider records, TXT ownership markers and DNSEndpoint status | Provider state matches the scoped requests |

Run the first two in the DNS Application. Batch zone and claim reads. Index by domain suffix, explicit reference, external target and source UID. Requeue all peers at both old and new owners on any contribution or binding change, even when their own generations stay constant. Watch status changes and deletions. Periodically recheck drift and refresh before expiry with jitter and bounded backoff. Missing or incompatible APIs, forbidden reads and stale status block dependent work only. Retry discovery for late installations.

Reconcile once per verified zone identity, canonical owner and uppercase record type. Derive one backend child name from a digest of that tuple. Verify its full immutable identity and DNS ownership before each write. Store the contributing source UIDs and their individual canonical values as protected metadata on the same request, updated atomically with the desired union. Index this membership by UID to rediscover prior targets after moves or interruption. A shared request must survive any single contributor. Never give it a controller owner reference to a contributor.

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

Publish the [independent module](go.mod), controller image and [chart](chart/) via the local [release inputs](release.json). Installation requires explicit selection of `charts/dns` with `namespace: isolated`. Keep DNS out of the platform distribution. Publishing or approving the Registry alone starts nothing.

- [Registry delegation](https://github.com/theking90000/chomage/issues/71) restricts `dns.chomage.dev` to that exact package path. Flux syncs both [public CRDs](chart/crds/) from the release digest. Keep the pinned [upstream definition](chart/upstream/) outside that directory. [Upstream approval](https://github.com/theking90000/chomage/issues/75) requires an explicit Application chart digest and must verify identity, establishment, upgrade and retention independently. Installation must not give ordinary sync access to the writer’s namespace.
- The UID-specific isolated account has `get/list/watch` on the two public kinds and `get/patch/update` on their status subresources in `chomage-apps`. It receives a projected API token and CA. No chart-created grants, Git writer, general Secret reads, Key access or provider credentials. [Native access](https://github.com/theking90000/chomage/issues/72) must be complemented by admission before enabling finalizer-only patches and tightly scoped source writes. Tests must deny spec changes, foreign children and inherited authority after replacement.
- [Opaque Keys](https://github.com/theking90000/chomage/issues/73) protect credentials in Git. The [restricted consumer](https://github.com/theking90000/chomage/pull/88) has a fixed entrypoint, no API token and a revision acknowledgement probe. ExternalDNS also needs an approved flag set and access to a single source namespace. The preview requests no consumer. A Key name never authorizes delivery.
- Keep provider effects disabled until [publication evidence](https://github.com/theking90000/chomage/issues/76) can be supplied online with ownership exclusion, complete source recovery and verified withdrawal. The [verification procedure](VERIFICATION.md) distinguishes local fixtures from outstanding integration evidence.

### What would allow a writer

The smallest additional workload contract would bind the approved writer image, fixed arguments, credential revision, Application UID and a dedicated source identity in a single review. The identity would need only reads of the approved private resources and updates to their status in its own source namespace. It must have no access to the ordinary declaration namespace. The DNS controller would separately need protected finalizer and owned child writes. Admission must check both old and new ownership and prevent template, namespace and source substitution. Recheck definition establishment before activating the writer, deny overlap on replacement and verify actual consumption before retiring an old credential.

Even those changes cannot make the [current backend](VERIFICATION.md#recovery-gate-and-remaining-blockers) safe. ExternalDNS would have to reject incomplete snapshots on every pass and its provider adapter would have to enforce the ownership precondition through each write and retry. Keep publication disabled until those behaviors and live lifecycle evidence are available.

For a publishing installation, retire records and verify cleanup before removing bindings, credentials, controllers or grants. Preserve the private checkout, encrypted Keys and independent provider access. Require fresh approval after cluster loss even when the ownership identity survives.
