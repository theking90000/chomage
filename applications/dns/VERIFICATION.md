# ExternalDNS publication and recovery checks

**Live publication remains unverified.** The controller assumes the [RestrictedWorkload contract](DESIGN.md#external-workload-contract) for guarded execution and complete provider observations. The standalone checker compares Cloudflare's control plane with an expected union. It cannot authorize publication or prove public resolution. Tests use synthetic responses.

## What was checked

The candidate is [ExternalDNS v0.23.0](https://github.com/kubernetes-sigs/external-dns/releases/tag/v0.23.0) at commit `a10c5665a5bc30e7163eb17e853e317964500e99`. The [Kubernetes image promotion manifest](https://github.com/kubernetes/k8s.io/blob/84042659deb9bb8383eb8dafe711736bdfb721d0/registry.k8s.io/images/k8s-staging-external-dns/images.yaml#L38) pins the multi-platform image.

```text
registry.k8s.io/external-dns/external-dns@sha256:1854499e2b08cee47c40a08e356bff20dcb192dbcfde8378fc3f900f12cad5a3
```

| Evidence from the pinned source | Consequence |
| --- | --- |
| The [upstream definition](https://github.com/kubernetes-sigs/external-dns/blob/a10c5665a5bc30e7163eb17e853e317964500e99/config/crd/standard/dnsendpoints.externaldns.k8s.io.yaml) permits an empty list. The [CRD source](https://github.com/kubernetes-sigs/external-dns/blob/a10c5665a5bc30e7163eb17e853e317964500e99/source/crd.go#L89-L182) collects zero candidates from `spec.endpoints: []` and can still update `status.observedGeneration`. | This shape can request last-contributor withdrawal while retaining the child. An endpoint with empty `targets` has different handling. Neither status nor child deletion proves withdrawal. |
| A [source error stops the pass](https://github.com/kubernetes-sigs/external-dns/blob/a10c5665a5bc30e7163eb17e853e317964500e99/controller/controller.go#L69-L130). A successful empty list reaches the [planner](https://github.com/kubernetes-sigs/external-dns/blob/a10c5665a5bc30e7163eb17e853e317964500e99/plan/plan.go#L201-L238). [Sync](https://github.com/kubernetes-sigs/external-dns/blob/a10c5665a5bc30e7163eb17e853e317964500e99/plan/policy.go#L31-L37) allows deletions of owned omissions. | An empty or partial recovery namespace can cause the loss of surviving records. A successful list from a cache is insufficient authorization. |
| The [TXT mapper](https://github.com/kubernetes-sigs/external-dns/blob/a10c5665a5bc30e7163eb17e853e317964500e99/registry/mapper/mapper.go#L95-L116) expands the lower-case type. The [registry](https://github.com/kubernetes-sigs/external-dns/blob/a10c5665a5bc30e7163eb17e853e317964500e99/registry/txt/registry.go#L215-L287) reads one TXT target and recognizes legacy markers. [Label serialization](https://github.com/kubernetes-sigs/external-dns/blob/a10c5665a5bc30e7163eb17e853e317964500e99/endpoint/labels.go#L106-L127) sorts the keys. | Require exactly one quoted marker with both the expected owner and `crd/<namespace>/<child>`. Reject collisions, alternate formats and orphaned markers. Reserve names starting with `_chomage-` for this installation in the zone. |
| The [Cloudflare adapter](https://github.com/kubernetes-sigs/external-dns/blob/a10c5665a5bc30e7163eb17e853e317964500e99/provider/cloudflare/cloudflare_batch.go#L401-L515) batches changes by record ID and retries failed batches individually. | It does not condition each edit on the current complete set and ownership marker. Changes can race or partially succeed. Two matching reads still cannot close this gap. |

## Scope of the candidate

One active, unpaused Cloudflare full zone per writer, verified by account ID, zone ID and exact apex. The read-only comparison checks A, AAAA, CNAME, SRV and quoted TXT data. The example dry run below limits itself to A and AAAA. The [writer request](operator/writer.go) selects all five types. The diagnostic requires an explicit `zone.provider` in comparison files and accepts only `cloudflare` for network reads. Wildcards and proxied answers are outside this profile. TTL belongs to ExternalDNS. Provider credentials remain separate.

- Use a dedicated API token limited to **Zone Read and DNS Read on this zone only** for the [standalone checker](cmd/verify/). Keep the token outside Git and supply it on standard input. The DNS reconciler receives no token.
- The Cloudflare writer needs a separate [Zone Read and DNS Edit token](https://github.com/kubernetes-sigs/external-dns/blob/a10c5665a5bc30e7163eb17e853e317964500e99/docs/tutorials/cloudflare.md#L20-L35) limited to that same zone. Never use global API keys. Only the approved writer may mount its token using `CF_API_TOKEN=file:/<private-mount>/token`.
- Use a nonsecret installation UUIDv4 preserved in the Application's Git values. [Stable identities](evidence/zone.go) derive from this UUID, provider, account, zone ID and apex. The child name additionally includes owner name and type. Kubernetes UIDs and rotated credentials do not enter these names. Every replacement still needs fresh approval and proof of authority.
- The only source is `externaldns.k8s.io/v1alpha1` DNSEndpoint in the exact derived namespace. The writer needs get/list/watch and status update there. Only the authorized DNS controller may maintain source specs. Prevent deletion, substitution, unauthorized overrides and workspace reuse through admission. A child in `chomage-apps` cannot be a source for this writer.

The candidate [flags](https://github.com/kubernetes-sigs/external-dns/blob/a10c5665a5bc30e7163eb17e853e317964500e99/docs/flags.md) below describe a **dry run** for the [example inputs](testdata/expected.json). Recompute the identifiers for real inputs. No other sources, default targets, migration flags or provider-specific overrides are allowed. The CRD source can attempt Kubernetes status updates even in a provider dry run.

```text
--dry-run --once --source=crd --provider=cloudflare --registry=txt --policy=sync
--namespace=chomage-dns-b167d84fc25aa3d73e143dd5189dc49f
--domain-filter=example.org --zone-id-filter=22222222222222222222222222222222
--txt-owner-id=chomage-b167d84fc25aa3d73e143dd5189dc49f
--txt-prefix=_chomage-%{record_type}.
--managed-record-types=A --managed-record-types=AAAA
--txt-cache-interval=0s --provider-cache-time=0s
```

## Repeat the local checks

From `applications/dns/`, run the module tests and display the example identities offline.

```sh
GOWORK=off go test ./...
GOWORK=off go run ./cmd/verify -describe testdata/expected.json
```

The generated marker for the example A set is `_chomage-a.www.example.org`. The tests cover exact answers across changing unions, duplicate contributions, foreign or colliding markers, incomplete and inconsistent provider responses, stale results and incomplete restored sources. They exercise the comparison logic with a fake HTTP transport. They do not execute the upstream image.

## User verification in an authorized test zone

1. Preserve independent zone access and a backup. Keep all writers stopped. Build a private comparison file following [the example](testdata/expected.json) from trusted intent and the approved zone binding. Include every owned union. The file is a diagnostic input, outside instance Git. Run `-describe` to get its namespace, owner, child names and expected marker contents.
2. With the read-only token, run the check below. It reads [zone details](https://developers.cloudflare.com/api/zones/methods/get/) and [all DNS records](https://developers.cloudflare.com/api/dns/records/methods/list/) twice. Each reading must fit in one complete page of at most 1,000 records and 8 MiB. The two inventories must agree on record identities, modification times, proxy settings and content. The entire read has a 10-second deadline. Evidence expires 30 seconds after the first request. Failed reads, clock discrepancies over 10 seconds or expired results require a fresh observation.
3. For each of A, AAAA, TXT, CNAME and SRV, verify creation, adding a second answer, duplicate contributions, replacement and removing one contributor. Confirm that a second pass leaves the provider unchanged. For final withdrawal, set `"targets": []` explicitly in the expected union and verify both answers and marker are absent. A missing or null field is invalid. Keep the retiring child and finalizers until this evidence and a fresh contributor check agree.
4. Verify that a foreign marker, matching unowned data, a second marker at the same name, a proxied address, an ownership change during observation and an interrupted batch all prevent success. Check that the recorded source namespace is the only one observed. Recheck after rotating the token. Preserve evidence of the image digest, approvals and results without storing tokens or raw provider responses.

```sh
GOWORK=off go run ./cmd/verify /private/expected.json < /private/zone-read-token
```

A provider check establishes a point-in-time comparison. For an empty test zone with no previous publication it cannot establish that an earlier withdrawal succeeded. Live lifecycle tests involving changes still require a separately authorized, isolated experiment with the pinned writer. No production mutation is supported.

## Recovery gate and remaining blockers

After cluster loss, keep the old writer fenced and leave every replacement without write credentials. Recover the original installation ID, verified destination, credentials and reviewed Git revision independently. Reconstruct **all** handwritten and derived claims from the current authorized parents. Missing parents, conflicting claims, a pending retirement or an unmatched surviving marker stop recovery. Never derive desired state by copying answers from the provider.

Once an authorized source controller has rebuilt the children, capture the complete list from the exact namespace with the instance CLI. Run the second command from the DNS module.

```sh
chomage kubectl get --raw "/apis/externaldns.k8s.io/v1alpha1/namespaces/$SOURCE_NAMESPACE/dnsendpoints" > /private/source.json
GOWORK=off go run ./cmd/verify -source /private/source.json /private/expected.json < /private/zone-read-token
```

The [source comparison](evidence/recovery.go) requires a nonempty complete list, unique live identities, exact names and namespaces, and one canonical nonempty endpoint per expected set. The provider check then requires the same complete union and ownership evidence, including no extra reserved markers. Preserve a mismatch for investigation. A legitimate empty recovery needs separate manual review.

**This diagnostic cannot start a writer.** A file cannot prove that the contributor inventory was complete, that source objects remain current or that a previous writer has stopped. Before enabling sync, verify that the workload runtime enforces those facts on every pass, including after a restart. Test refusal of stale permits, mismatched source revisions and recovery without approval for the observed revision. It needs one exclusive writer, a protected source snapshot bound to the reviewed revision and current UIDs, and provider-side exclusion or a conditional transaction covering both markers and answers. It must re-observe after ambiguous results. Upstream polling and Cloudflare's individual retries do not establish those guarantees. Live provider round trips, interrupted withdrawal and recovery remain unverified. TXT also needs single- and multi-answer tests for explicit segments, escaped content and values spanning the 255-octet boundary.
