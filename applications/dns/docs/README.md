# DNS

The optional DNS Application checks Cloudflare [zones](resources/dns-zone.md) and [A and AAAA records](resources/dns-record.md) together. It reports which zone each record selects and the complete proposed set of addresses.

**This release makes no DNS changes.** It runs a declaration checker. ExternalDNS stays stopped, with no writer credentials, finalizers or DNSEndpoints. No chart setting enables publication. Keep any existing DNS service and its recovery access in place.

## Install the preview

Use a platform that supports Registry group delegation and approval of upstream definitions. Check that the selected Registry contains the chart and its controller image. The examples describe version `0.1.0` and do not guarantee its availability.

1. In your private checkout, add the mapping from [registry.yaml](../examples/registry.yaml) to the [Registry](../../../docs/resources/core/registry.md) that supplies the chart. Preserve existing mappings. Only one Registry can delegate `dns.chomage.dev` and only one Application can provide that group.
2. Copy [dns.yaml](../examples/dns.yaml). Choose a unique lowercase UUIDv4 once for `spec.values.installationID` on the [Application](../../../docs/resources/core/application.md). Keep it in Git through upgrades and recovery. The example uses an illustrative Key name. You do not need an actual provider credential for this preview.
3. For approval of the bundled upstream definition, set `spec.digest` on the Application to the exact OCI **chart manifest** digest from the verified release. A version-only installation can run the preview without this approval. A controller image digest cannot identify the chart.
4. Run `chomage --validate`. The [offline report](../../../docs/cli/validate.md#resources-supplied-by-an-application) lists deferred checks for unavailable schemas. To check the DNS specs locally add `--schemas /path/to/dns/chart/crds`. Include schemas for other external declarations in the checkout as well. Keep the upstream definition outside this directory.
5. Commit and push the Registry, Application, DNSZone and DNSRecords to `main`. They can share one commit. Review `chomage --plan` and run `chomage` to approve the exact package delegation. Allow Flux to catch up and repeat the review for the upstream definition. Check the source, live Application UID, digest, definition and spec hash. Refuse any takeover of another owner’s definition.

The chart contains the matching upstream DNSEndpoint definition and pins ExternalDNS v0.23.0. No second Application or user-authored backend object is needed. A Registry alone starts no workloads.

## Check the result

Run these commands from the instance checkout.

```sh
chomage kubectl -n chomage-apps get applications.chomage.dev dns
chomage kubectl -n chomage-apps get dnszones.dns.chomage.dev,dnsrecords.dns.chomage.dev
chomage kubectl -n chomage-apps get dnsrecords.dns.chomage.dev first -o yaml
```

With the example, look for `status.proposal.contributors: 2` and targets `192.0.2.1` and `192.0.2.2` on both records. Set both values to the same address to see two contributors and one target. Remove one declaration and check the remaining proposal after Flux syncs the edit.

If you approved the upstream definition, verify its owner labels, stored versions, accepted names and `Established` condition with `chomage kubectl get crd dnsendpoints.externaldns.k8s.io -o yaml`. Check that `chomage --plan` shows no pending definition changes. Approval grants no writer access.

The isolated controller reads both inventories every 15 seconds and patches only changed status with UID and resource version checks. It has no access to Keys, provider tokens, Secrets, source writes or Git. It can start while definitions and grants are becoming available.

| Observation | What to check |
| --- | --- |
| Missing status or old `observedGeneration` | Check Application readiness, established public definitions and the isolated runtime account’s read and status grants. A stopped controller can leave old proposals behind. |
| `InventoryUnavailable` | Check access to both APIs. A failed or partial read blocks comparison. |
| `InstallationIDRequired` | Supply the installation UUID on the DNS Application. Never rotate it to resolve a conflict. |
| `ZoneNotFound`, `AmbiguousZone` or `ZoneTerminating` | Check the selected zone and any explicit reference. A terminating child zone blocks fallback. |
| `InvalidZone`, `InvalidRecord` or `ClaimConflict` | Check address family, names, duplicate zone IDs and all records sharing this set. |
| `PublicationDisabled` | Expected even on a healthy installation. Check the proposal. Supplying a token cannot enable publication. |

The Application can report a deployed chart while every DNS resource reports `Ready=False`. A proposal describes the last evaluated declarations. It cannot establish ownership, provider answers or successful cleanup.

## Upgrade, removal and recovery

Keep the same Application, Registry mapping and installation UUID when upgrading. Review changes to definitions and release pins before approval. The workload runs in `chomage-app-dns` for the example. Its UID-specific ServiceAccount receives a projected Kubernetes API token and CA.

Remove records from Git before their zones. Check that Flux pruned the declarations, then remove the Application and verify its workload and grants are gone. Only then withdraw the group mapping through bootstrap if no longer needed. Definitions and the workload namespace are retained. A replacement Application cannot automatically claim existing definitions. Preserve the private checkout and review [Registry ownership](../../../docs/resources/core/registry.md) before reinstalling.

This version creates no provider state to remove or restore. If external records or ownership markers already exist, preserve them, maintain independent provider access and investigate their actual writer. Never start ExternalDNS sync against a partly reconstructed source namespace.
