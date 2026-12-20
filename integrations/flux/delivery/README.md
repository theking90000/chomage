# Flux delivery and verification

Bootstrap calls `Reconcile` after authenticating the platform and checking the [Flux controllers](../controllers/). It supplies the same read-only Git source used for machine reconciliation, authenticated API access and credentials from the unlocked master session. `--plan` compares the bindings without writing. Delivery has no Git publication capability.

With `--json`, look for `gitops` in the plan. A proposed correction (`drift`) or a dependency still progressing (`pending`) appears in `plan.changes` and gives exit 2. A current failure (`failed`), a refusal requiring intervention (`blocked`) or an unavailable observation (`unknown`) appears in `plan.blockers` and gives exit 3. Only progress can populate `delivery.pending`.

## Authority for one invocation

A reviewed commit on the instance's `main` branch declares what to reconcile. The CLI unlocks the encrypted identities, verifies the checkout and authenticates remote `main`. Standalone delivery, persistent profile approvals and per-binding confirmation callbacks have been retired. An old `delivery.json` is ignored and left untouched. Recovery needs the trusted checkout and master password. [Explicit edits and destructive machine operations](../../../docs/ownership.md) retain their separate approvals.

Delivery binds the plan to the cluster, CA pins, observed system UID, the name and hardware UUID of every control plane, Git URL and revision, namespaces, chart source and platform pin. It locks the temporary session directory and compares the private reader and SSH host pin files with the unlocked credentials. The cluster writer is distinct from the reader. The bootstrap publisher stays outside delivery.

Before applying changes, delivery rechecks the clean checkout and exact remote revision. It repeats the remote check before expanding Application permissions, granting self-update, starting repository delegation, resuming after a chart wait and reporting convergence. Each write group rechecks the local revision, system UID and dependencies. Each submission checks the bound scope and session files. A conflict requires another observation. A missing reply alone never proves that an object is absent.

## Platform releases

The [platform sync](../../../docs/gitops.md#chomage-api-definitions) reads a pinned OCI artifact independently of the Git artifact. Flux manages both component releases. Bootstrap checks the selected artifact, Kustomization, both chart sources, HelmRelease generations and chart digests, and both controller rollouts. See [platform diagnostics](../../../docs/gitops.md#operator).

Bootstrap waits for the applied Git revision, verifies the live Cluster and Application and tests admission before delegating the OCI digest to the operator. Revocation precedes a manual digest update. Controller Roles can gain the exact missing declaration reads under UID, resource version and prior rule checks. The sync reader can get only the instance Kustomization.

## Enabling Applications on an existing binding

Delivery checks the selected Registry or canonical chart URL, a healthy Helm controller and the complete owned core binding. An existing repository URL cannot be replaced automatically. The installer verifies the release account, Role, RoleBinding and source in order, including surviving grants after interruption. It checks RoleBindings and pods using the dedicated accounts and rejects unexpected existing releases.

Once the Git source has the intended revision and any required HTTP chart index is ready, delivery can append the Application rule to the `chomage-reconcile` Role. The JSON patch tests the UID, resource version and exact previous rules. Only the Application controller manages ordinary HelmReleases. The Git reader, reconciler and workload installer remain separate. The installer can manage workloads and Helm storage Secrets in its namespace. No general RBAC repair or downgrade is attempted.

## Delegating access to one repository client

An explicit [RepositoryApplication](../../../docs/resources/README.md#repositoryapplication) selects one protected release, a chart digest and read or write access. Delivery checks capacity and revalidates the source independently of the ordinary binding. A five-minute deadline bounds the write sequence including the OCI wait. Before each write it verifies the object sequence, both namespace boundaries, the underlying binding and cluster identity.

The isolated [resources](../resources/repository.go) include a digest-pinned OCIRepository, separate installer and runtime accounts, and immutable Git Secrets. A mismatched live object blocks further delegation. Once Flux reports success, delivery checks the observed chart digest and release version, compares the full HelmRelease spec and rechecks the ordinary binding. The installer can create Deployments and read Secrets throughout this one namespace. Kubernetes [cannot restrict top-level create by object name](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#referring-to-resources). Protect all installer permissions accordingly. Removing the declaration requires explicit review of retained access.

## Verification limits

Delivery checks object identity, labels and [field ownership](https://kubernetes.io/docs/reference/using-api/server-side-apply/). It accepts only recognized defaults and narrow repairs to owned fields. It verifies write receipts and reads objects back by UID. Convergence requires the full binding and current Flux generation and revision. An [OCI HelmRepository](https://fluxcd.io/flux/components/source/helmrepositories/#helm-oci-repository) can have an unobserved generation without an index artifact. That binding alone cannot prove chart availability. Ordinary workload rollout health is a separate concern.

Restrict concurrent administration. A privileged actor can imitate managed-field metadata. Namespace checks cannot exclude cluster-wide grants, other authorizers or future changes. Git and Kubernetes offer no transaction across these reads and writes. Inspect a partial result with a fresh plan.

`go test ./integrations/flux/delivery` uses synthetic sessions and API responses. The [isolated API suite](../../../tests/local_api.sh) exercises real Kubernetes admission and RBAC with simulated controller status.
