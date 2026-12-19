# Dashboard data requirements

## Product guarantees

Git holds desired configuration. Runtime state, monitoring and application-specific observations can arrive independently. A change to the desired revision carries no evidence of deployment or healthy probes. Unknown, absent and present are distinct outcomes. Never expose secret values in previews, logs, history, errors or example data.

An instance resource has a kind and a name. Paths, document order and wizard history are incidental. Multiple resources can share one YAML stream. A review needs the complete authorized change, including any affected references, on a specific base revision. Only an explicit user edit can request publication.

## Information the views consume

These are view needs. The sample names, options and relationships below are frontend assumptions wherever the product has yet to define them.

| Workflow                    | Desired configuration                                                                                                            | Runtime and observations                                                                                                    | Actions and feedback                                                                                                                    |
| --------------------------- | -------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| Open the workspace          | Cluster identity, repository, branch and desired revision                                                                        | Applied revision, access scope, freshness, cluster capacity and recent activity                                             | Show loading, retained values during refresh, recoverable failure, stale or partial coverage and read-only access                       |
| Inspect an application      | Identity, version, replica count, enabled services, app-specific options and overrides                                           | Deployed version and revision, reconciliation phase, pods and containers, app-specific checks, business records and metrics | Compare revisions and replicas, navigate to affected workloads or logs, stage settings or a record override                             |
| Inspect a node              | Machine and membership identity, scheduling, pool, update policy, monitoring and network settings                                | Reported OS, architecture, resources, requests, current usage, readiness, peers, workloads and logs                         | Show capacity and requests separately, follow workload relationships, propose settings without moving observed pods                     |
| Plan installation           | Available templates, configurable defaults and dependencies, placement constraints, storage and access options                   | Available providers, groups, databases and eligible targets                                                                 | Preserve unfinished setup, diagnose missing prerequisites, show proposed workload, sidecars and routes, review related changes together |
| Trace traffic               | Managed zone, scope, provider and credential reference, hostname, certificate selection, distribution, targets, service and port | Endpoint availability, eligible node addresses, actual pod placement and readiness                                          | Filter by zone, trace one route, inspect shared resources, preview address changes and identify invalid dependencies                    |
| Investigate operations      | Provider relationships and configured integrations                                                                               | Timestamped samples with units and range, log entries by source and level, alerts, volume snapshots and events              | Filter, scope and refresh. Distinguish an empty result from unavailable observations. Acknowledgement in the demo is local              |
| Inspect access and platform | Declared SSO clients, platform versions, reconciliation preferences                                                              | Current account, permissions, connected providers and group mappings                                                        | Explain unavailable editing and differentiate requested versions from observed versions                                                 |
| Review and inspect history  | Base revision, changed resources, original and proposed values, authorized patch and affected documents                          | Revision, author, message, time, resource associations and subsequent reconciliation                                        | Inspect a patch or raw text, undo one edit, discard a resource, return to its editor or revisit an earlier revision                     |

## Consistency and update behavior

- Keep stable identities across lists, tabs, search, charts and the graph. Use independent timestamps, scopes and availability for observations that can age or fail separately. A failed refresh should retain the last usable values with an explanation.
- A draft remembers the revision and original values it edits. A background change must preserve the draft and flag conflicts. Require a new review when the base moves. Do not silently drop unrelated fields, pending edits, comments or other documents.
- Validate a proposed collection together. A route needs a compatible zone, certificate selection and application. A local-only target needs a ready local workload. Display estimates for a proposed installation separately from observed placement. An unresolved dependency blocks submission and should link back to its editor.
- Distinguish submission in progress, refusal with correction guidance, revision conflict, ambiguous outcome and acceptance. A timeout after a possible write requires an authoritative check before retry. Acceptance leaves the draft visible and read-only until the corresponding desired revision is observed. Runtime state and probes can lag or fail independently.
- For example, going from one replica to two can produce one ready pod against two declared replicas. Keep the existing observation and its age. A ready deployment may still report a degraded application probe.

## Assumptions to resolve

The fixture uses one snapshot, one example file per change, simple revision equality, sample DNS A records, one provider per capability, one installation per template and illustrative placement estimates. The local YAML preview and network planning vocabulary do not establish supported resource kinds, file layout or backend contracts.

- Which edits and related documents can the current identity inspect, review and submit? How will redacted or protected fields affect patch visibility and undo?
- What proves that an accepted change is included if a newer revision is observed first? Which authority can resolve an ambiguous submission?
- Which source owns endpoint eligibility, DNS propagation, certificate readiness, placement, scheduling limits and integration dependencies? Which are declarations, predictions or independent observations?
- How should observation timestamps, coverage, retention and missing samples be reported for metrics, logs, health and application-specific records? When is a resource known absent?
- What are the scopes and lifetimes of alert acknowledgements, storage recovery operations, account sessions and permissions? Which application-specific controls are supported?
