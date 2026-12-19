# Delivery approval and verification

`Run` and `RunWithProfile` bind a healthy, verified platform to its instance
on `main`. Use `planOnly` for an inspection with no approvals, Git publication
or Kubernetes writes. Delivery assumes the controller installation already
exists. The [controller installer](../controllers) owns that separate step.

## Approval scope

An operator policy in the selected private profile's `delivery.json` binds
the system UID, control plane UUID, exact Git URL and branch, both
namespaces, Git host key digest, expiration, the platform artifact and chart source. A missing or
empty `charts` field covers only a core binding with no applications.
Enabling charts requires the exact canonical HTTPS or OCI URL from
the selected Registry or `Cluster.spec.charts`, including any explicit port, path or trailing slash.
A different URL requires a new policy. Changing a live repository URL
remains outside the repair scope even after a policy change.

An operator without a policy can approve the proposed binding for five
minutes through `Confirm`. The approval exists in memory and covers the same
fields. A recovered profile carries no implicit write approval. The presence
of a conflicting or expired policy blocks this one-run path. A Git
publication always requires confirmation.

## Platform releases

The [platform sync](../../../docs/gitops.md#chomage-api-definitions) reads a pinned OCI artifact independently of the Git artifact. Flux manages both component releases. Bootstrap checks the selected artifact, Kustomization, both chart sources, HelmRelease generations and chart digests, and both controller rollouts. See [platform diagnostics](../../../docs/gitops.md#operator).

Bootstrap waits for the applied Git revision, verifies the live Cluster and Application and tests admission before delegating the OCI digest to the operator. Revocation precedes a manual digest update. Controller Roles can gain the exact missing declaration reads under UID, resource version and prior rule checks. The sync reader can get only the instance Kustomization.

## Enabling Helm on a core binding

The platform must already have a healthy Helm controller. With a matching
chart scope, delivery recognizes one permission change to the existing
`chomage-reconcile` Role. It requires the complete owned core binding and
the original Chomage resource rule. The operator must separately confirm the
Application permission through `Confirm`, even with a standing policy.
The callback can therefore be called twice in one invocation.

The helper verifies the release account, Role, RoleBinding and source,
creating missing resources in that order. Recovery checks the dependencies
of each surviving grant before planning writes. The Git reader and reconciler remain separate from
the workload account, which can manage workload resources and Helm storage
Secrets in the workload namespace. The helper checks the namespaced
[RoleBinding inventory](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#rolebinding-and-clusterrolebinding),
looks for pods using the dedicated accounts and rejects existing HelmReleases
before granting access.

The permission change waits for the intended Git revision
and trusted HTTP index when applicable. It appends a single rule granting
get, list, watch, create, patch, update and delete on Applications. Only the dedicated controller manages ordinary HelmReleases. The
JSON patch tests object UID, resource version and exact prior rules.
There is no general RBAC repair, downgrade or automatic cleanup.

## Delegating access to one repository client

An optional [RepositoryApplication](../../../applications/dashboard/examples/) has a separate five-minute review even if an operator policy already covers ordinary delivery. A shorter policy expiry still applies. Before each write the helper verifies the object sequence, both namespace boundaries and the underlying binding. It checks the current Git commit, cluster identity and approval again at dispatch.

The isolated [resources](../../../applications/flux/repository.go) include an OCIRepository pinned by digest, separate installer and runtime accounts, and immutable Git Secrets. A mismatched live object blocks further delegation. Once Flux reports success, the helper checks the observed chart digest and release version, compares the full HelmRelease spec and rechecks the ordinary binding. The installer can create Deployments and read Secrets throughout this one namespace. Kubernetes [cannot restrict top-level create by object name](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#referring-to-resources). Protect all installer permissions accordingly.

The [local API suite](../../../tests/local_api.sh) runs a private API server and etcd inside a disposable network namespace. It checks admission, permission reviews and server-side dry runs with synthetic fixtures. It supplies simulated controller status. It requires the public artifacts listed in the script and an available unprivileged user namespace.

## Verification limits

The helper checks object identity, labels and
[field ownership](https://kubernetes.io/docs/reference/using-api/server-side-apply/)
on all managed objects. It compares all declared values, accepts only
specific Kubernetes and Flux v2.10.2 defaults, and permits repairs only
to exclusively owned timing fields, registry pull data and the narrowly scoped transitions above.
Each write checks the approved Git
head and system UID, then verifies its receipt and the same object by
UID. Convergence checks the full binding and current Flux generation
and revision. [OCI HelmRepository](https://fluxcd.io/flux/components/source/helmrepositories/#helm-oci-repository)
can have an unobserved generation without an index artifact. An exact OCI HelmRepository binding cannot prove chart availability. The isolated OCIRepository has its own readiness and digest checks.
Ordinary workload installation and rollout health are separate concerns.

Use a trusted API server and restrict other writers during the transition.
A privileged actor can imitate managed-field metadata. The namespace
checks cannot exclude cluster-wide grants, other authorizers or future
concurrent changes. Kubernetes provides no transaction across these
resources and Git. On conflict, inspect the partially applied state and
use a fresh plan. Never assume a lost response means a write failed.

`go test ./integrations/flux/delivery` uses synthetic policy files and a
simulated API. It performs no cluster or Git network operations.
