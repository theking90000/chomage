# Flux delivery and verification

Bootstrap calls `Reconcile` after authenticating the platform and checking the [Flux controllers](../controllers/). It supplies the same read-only Git source used for machine reconciliation, authenticated API access and credentials from the unlocked master session. `--plan` compares the bindings without writing. Delivery has no Git publication capability.

With `--json`, look for `gitops` in the plan. A proposed correction (`drift`) or a dependency still progressing (`pending`) appears in `plan.changes` and gives exit 2. A terminal failure (`failed`), a refusal requiring intervention (`blocked`) or an unavailable observation (`unknown`) appears in `plan.blockers` and gives exit 3. Bootstrap waits for Flux to retry a failed attempt within the existing deadline. A current `Stalled=True` stops verification unless the attempt belongs to an older revision. Bootstrap never triggers the retry.

## Authority for one invocation

A reviewed commit on the instance's `main` branch declares what to reconcile. The CLI unlocks the encrypted identities, verifies the checkout and authenticates remote `main`. [Explicit edits and destructive machine operations](../../../.github/OWNERSHIP.md) retain their separate approvals.

Delivery binds the plan to the cluster, CA pins, observed system UID, the name and hardware UUID of every control plane, Git URL and revision, namespaces, Registries, Applications and platform pin. It locks the temporary session directory and compares the private reader and SSH host pin files with the unlocked credentials. The cluster writer is distinct from the reader. The bootstrap publisher stays outside delivery.

Before applying changes, delivery rechecks the clean checkout and exact remote revision. It repeats the remote check before expanding Application permissions, granting self-update, resuming after a source wait and reporting convergence. Each write group rechecks the local revision, system UID and dependencies. Each submission checks the bound scope and session files. A conflict requires another observation. A missing reply alone never proves that an object is absent.

## Platform releases

The CLI reconciles four Kustomizations in `chomage-sync`. The [distribution](../../../distribution/README.md) selects the components. The [platform inventory](../resources/platform.go) limits which releases and installers the bundle can use.

The CLI derives the distribution’s CRD installer grants and admission policies from the [resource catalog](../../../configuration/catalog/). Each definition must match the approved group, kind, plural and version.

When the distribution includes the editor, admission checks Permission rules for distribution groups against the same catalog. For other groups, it requires explicit resource names. Bootstrap verifies those names against the installed definitions before granting access. Bootstrap stops if the installer is already active without the Permission policy or its binding. Such installations need a separate migration before upgrading.

| Kustomization | Input | Installer |
| --- | --- | --- |
| `chomage-crds` | Resource definitions from the pinned OCI bundle | `chomage-crds-install` applies approved definitions. Pruning is disabled and the installer cannot delete them. |
| `chomage-platform` | Component HelmReleases from the same bundle | `chomage-platform` manages the named releases in their assigned namespaces. |
| `chomage` | Declarations in the distribution’s API groups | `chomage-reconcile` applies Chomage resources in `chomage-apps`. |
| `chomage-extensions` | Declarations in other groups from the same Git revision | `chomage-extension-sync` applies resources supplied by Applications in `chomage-apps`. |

Both `chomage-platform` and `chomage` wait for the distribution’s resource definitions. Removing a definition from the bundle leaves the API and its stored resources in place.

`chomage-extensions` waits for `chomage`. The two [instance syncs](../resources/split.go) select declarations by API group so an Application can supply a definition needed by another document in the same file. The [Application controller](../../../applications/core/operator/definitions.go) derives an OCIRepository and Kustomization in `chomage-apps`. Both normally use `chomage-def-<application>`. Flux selects the chart’s `crds/*.yaml` files at the release digest and reconciles them as `chomage-definition-sync`. The Kustomization leaves CRDs in place on withdrawal.

For an [explicit delegation](../../../docs/resources/core/registry.md#delegating-an-api-group), the OCIRepository and impersonated ServiceAccount share a `chomage-pub-…` name derived from Registry, repository prefix, credential reference and relative package path. Bootstrap records this identity, its URL and its groups in the Registry approval ConfigMap. [Admission](../resources/extensions.go) binds the source URL and pull Secret to that approval, the sync identity to that local source and CRD writes to the authenticated identity. The shared installer cannot write under `chomage.dev`. Both installers must preserve the instance, provider UID and Flux ownership on updates.

The [access controller](../../../applications/core/access/grants.go) checks the Flux inventory and the established definitions before granting access to `chomage-extension-sync` and isolated providers. It retains the grants Flux needs to prune declarations until both instance syncs have applied the current Git revision.

Bootstrap checks the selected artifact, schema and component Kustomizations, HelmRelease generations and chart digests, and component rollouts. Each HelmRelease selects the chart by digest with an [inline OCIRepository](https://fluxcd.io/flux/components/helm/helmreleases/#chart-template). Flux manages the generated chart sources. See [platform diagnostics](../../../docs/cli/diagnose.md#chomage-is-still-updating).

Bootstrap waits for the applied Git revision, verifies the live Cluster and Application and tests admission before delegating the OCI digest to the operator. Revocation precedes a manual digest update. The operator retains named read access to the platform source and the instance, schema and component Kustomizations after revocation.

An isolated chart can also request [private upstream definitions](upstream.md). Bootstrap reviews and verifies these separately. They grant no access to the instance sync or workloads.

## Enabling Applications on an existing binding

Delivery checks the declared Registries, a healthy Helm controller and the complete owned core binding. An existing repository URL cannot be replaced automatically. Bootstrap verifies the reconciler account, Role, RoleBinding and registry approvals, including surviving grants after interruption. It checks RoleBindings and pods using the dedicated accounts and rejects unexpected existing releases.

Once the Git source has the intended revision, delivery can append the Application rule to the `chomage-reconcile` Role. The JSON patch tests the UID, resource version and exact previous rules. Only the Application controller manages ordinary HelmReleases. The Git reader, reconciler and workload installer remain separate. The installer can manage workloads and Helm storage Secrets in its namespace. No general RBAC repair or downgrade is attempted.

The [access controller](../../../applications/core/access/workloads.go) derives [namespace grants](../resources/workload.go) from Application placement. It reconciles the default group, one installer per named group and a dedicated runtime and installer for each isolated client. It retains installer grants until Helm has finished uninstalling, then removes obsolete grants and identities. Chomage retains the namespace. Check the chart’s data retention policy and your backups before uninstalling. See [upgrading to version 8](../../../docs/cli/update-chomage.md#upgrading-to-version-8).

Bootstrap records approved repository prefixes and credential references in ConfigMap `chomage-apps/chomage-registries`. The [HelmRelease admission policy](../resources/operator.go) uses that map to constrain each inline OCI chart source and its pull Secret. The Application controller, access controller and updater check the same approval. Adding and withdrawing whole Registries requires bootstrap. To change an approved repository or credential reference, declare a new Registry and move its consumers.

## Restricted credential delivery

An [opaque Key request](../../../docs/resources/core/key.md#delivery-to-an-application) selects one isolated Application. Only bootstrap can approve and project its contents into the [dedicated consumer](credentials.md). The Application and its Helm installer have no role in this namespace.

## Editor isolation

Bootstrap sets up a dedicated `chomage-editor` namespace. Only the editor installer may deploy the service there. The runtime can create TokenReviews and SubjectAccessReviews, read the named Git source, instance sync and [live resource catalog](../../../applications/core/definitions/discover.go), and update the named ConfigMap containing its public certificate. ServiceAccounts can read the public certificate. Each [Permission](../../../docs/resources/editor/permission.md) produces an independent Role and RoleBinding in the sync namespace. Bootstrap checks managed ownership, withdraws obsolete bindings before retargeting them and verifies the resulting inventory. The Permission controller observes the same grants with read-only RBAC access. Only the editor namespace receives a writer. Bootstrap refuses to seed Git credentials under existing workloads. Selection of a platform bundle authorizes its editor executable to use that writer.

## Updater authority

The [updater](../resources/updater.go) runs in `chomage-updater` with its own installer and runtime accounts. It writes Registry and UpdatePolicy status. It can read approved pull credentials and request Application edits through the editor. Its default-group Application patch grant includes package and values changes. The editor limits its named-group changes to pins and rejects changes to isolated clients. Bootstrap grants access to patch `Application/chomage` only when an automatic UpdatePolicy includes `chomage`. The operator's separate `Cluster.spec.operator.selfUpdate` delegation controls whether it can deploy a Git-selected platform digest.

## Verification limits

Delivery checks object identity, labels and [field ownership](https://kubernetes.io/docs/reference/using-api/server-side-apply/). It accepts only recognized defaults and narrow repairs to owned fields. It verifies write receipts and reads objects back by UID. Convergence requires the full binding and current Flux generation and revision. Ordinary workload rollout health is a separate concern.

Restrict concurrent administration. A privileged actor can imitate managed-field metadata. Namespace checks cannot exclude cluster-wide grants, other authorizers or future changes. Git and Kubernetes offer no transaction across these reads and writes. Inspect a partial result with a fresh plan.

`go test ./integrations/flux/delivery` uses synthetic sessions and API responses. The [isolated API suite](../../../tests/local_api.sh) exercises real Kubernetes admission and RBAC with simulated controller status.

## Additional runtime reads

The Application controller asks Flux to resolve the selected chart through `chomage-meta-<application>`. Both controllers verify the source and current revision before interpreting OCI manifest annotations. The Application controller pins Helm and the definition source to that digest. Existing releases retain their placement.

When the Registry delegates reads, the access controller verifies the requested subset against the approved rules and established APIs. It creates `chomage-read-<application>` after Helm reports the selected digest ready. On a subsequent pass it verifies the Role and release before binding the UID-specific account. A separate admission policy holds the release until the controller withdraws the binding and Role.

For individual approval, bootstrap obtains [native rules](../../../docs/resources/core/application.md#additional-runtime-access) from the OCI Helm configuration verified against the selected manifest digest. It compares the Git-owned Application with the live object, checks the exact generated HelmRelease including values and post-renderers, and requires current readiness at that digest. The provider's automatic status grant stays under the access controller.

Each `chomage-runtime-<application>` Role doubles as an admission policy parameter. It prevents replacement of the HelmRelease spec or owner while preserving finalizer updates and deletion. Bootstrap probes admission using an allowed and a denied dry run before creating a binding. After interruption it re-observes the Role, checks for unexpected bindings and requires approval before activating access. A missing binding can be repaired. Unrecognized subjects, conflicting field ownership and incomplete lists block the affected change.

Revocation deletes the binding conditionally and confirms absence before deleting the Role. Bootstrap can release an obsolete grant while the extension sync is waiting for a definition in the next chart. It verifies the current Git revision before granting the replacement. Check admission propagation, release upgrades, withdrawal, and the actual allowed and denied reads under the isolated account during integration.
