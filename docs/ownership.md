# Reconciliation ownership

**Git holds desired state.** The CLI runs once with master authority. Flux, the Chomage controllers, Talos and Kubernetes keep running after the CLI exits. A controller observing an object does not necessarily have permission to change it.

The matrix classifies the **effect** of a declaration. For example, Flux can synchronize a `ClusterAccess` object while only bootstrap can change the Talos firewall. “Both” identifies a handoff or a shared calculation. The last column says which component can write each part.

| Change or responsibility | Owner | Who acts |
| --- | --- | --- |
| Recover credentials from a private checkout and master password | Bootstrap only | The [profile code](../infrastructure/bootstrap/profile/) decrypts identities, derives public keys and prepares temporary clients. Master material stays outside Kubernetes. |
| Verify the checkout, remote revision, machine identity, cluster identity and trust anchors before privileged writes | Bootstrap only | The CLI binds [delivery](../integrations/flux/delivery/) to the master session and exact published revision. It stops on inconsistent or ambiguous evidence. Reopen the trusted checkout and observe again after interruption. |
| `Machine` discovery and Debian handoff | Bootstrap only | The [installer](../infrastructure/bootstrap/installation/) verifies SSH and hardware, prepares Talos and requires approval before disk erasure. |
| `Cluster` and `ClusterMember` provisioning | Bootstrap only | Install the first control plane and initialize an observed empty etcd once. The [installer](../infrastructure/bootstrap/installation/worker.go) orders unregistered members for both plan and apply. Talos joins each additional control plane to etcd. Bootstrap verifies voting membership and cluster identity before admitting the next machine. Only [explicit replacement](recovery.md#replace-a-failed-control-plane) can remove a fenced voter and its stale Node, after renewed checks and administrator approval. Version declarations constrain installation and verification. They do not schedule automatic upgrades. |
| `RetiredMachine` | Bootstrap only | Check both former name and hardware UUID against authenticated Kubernetes membership. Stop for review on a match or incomplete evidence. No automatic drain, voter removal or wipe. |
| `Network`, `NetworkMember` and WireGuard `Key` changes on hosts | Bootstrap only | Render and verify peers, routes, forwarding and network isolation. Verify [independent host edits before admitting workers](../infrastructure/bootstrap/installation/README.md#adding-workers-and-peers-together). Preserve prepared peers across interruptions. External peers import their own [exported configurations](../infrastructure/networking/README.md#export-a-client-configuration). |
| Relay failover | Bootstrap and external peers | An optional [trusted workstation watcher](../infrastructure/networking/README.md#watching-managed-peers) owns the active relay choice on managed peers. It verifies peer state and runs end-to-end probes through an administrator-installed DaemonSet. External Linux peers watch their own interface. The Network controller still reports declared topology. |
| `ClusterAccess`, inferred node rules and recovery access | Bootstrap only | Derive the Talos firewall from membership and explicit API grants. Reconcile grant removal from Git. These grants confer connectivity only. |
| Control plane and CoreDNS memory requests | Bootstrap only | Apply [targeted adjustments](../infrastructure/bootstrap/memory.go) to recognized configurations. Verify the control plane and the CoreDNS Deployment generation and rollout before Flux installation. |
| Flux installation and Flux's **own** CRDs | Bootstrap only | Install the [pinned Flux controllers and prerequisites](../integrations/flux/controllers/) needed before a HelmRelease can exist. |
| Trust boundaries | Bootstrap only | Own platform namespaces, service accounts, RBAC, admission policies and the operator self-update grant. |
| Git, operator age and `Registry` credentials | Bootstrap only | Project scoped Secrets for the Git reader, separate writer, operator identity and private package pulls. Project repository application credentials only under their explicit grant. |
| Platform trust and sync | Bootstrap only | Seed the GitRepository, both Kustomizations, HelmRepository and platform OCIRepository. Lock the platform source URL and grant only scoped installer access. The digest handoff is described below. |
| Platform chart sources and both HelmReleases | Cluster only | Flux kustomize-controller applies the [pinned bundle](../applications/chomage/release/), checks health and prunes obsolete resources within its permissions. |
| `RepositoryApplication` authorization | Bootstrap only | Revalidate the committed access grant, isolation, capacity, chart and Git revision before seeding the protected release in `chomage-repository`. Removing the declaration requires explicit review of retained access. |
| Git and OCI artifact retrieval | Cluster only | Flux source-controller fetches the configured revision or digest and publishes artifact status. |
| Chomage **CRD objects** | Cluster only | Flux helm-controller installs and upgrades the [schema chart](../applications/chomage/crds/chart/crds/) using the dedicated installer. |
| Chomage **resource instances** | Cluster only | Flux kustomize-controller applies and prunes declarations from `main` in the workload namespace. This includes encrypted `Key` objects. |
| Ordinary `Application` → HelmRelease | Cluster only | The [Application controller](../applications/chomage/operator/application.go) resolves any Machine reference before creating or correcting its owned release. It preserves the release on invalid or uncertain input and refuses foreign releases. Kubernetes garbage collection follows the owner reference on removal. |
| Helm installation, upgrade and workload drift | Cluster only | Flux helm-controller uses each release's installer identity. It reconciles the operator, ordinary apps and approved repository apps. Helm maintains release history. |
| Workload lifecycle | Cluster only | Kubernetes controllers maintain Deployments, ReplicaSets, Pods and Services. The scheduler places Pods and kubelets run them. |
| Host runtime and cluster services | Cluster only | Talos applies machine configuration and runs node services. Kubernetes and etcd maintain runtime state. No in-cluster Chomage controller receives Talos admin credentials. |
| Platform recovery | Both | Bootstrap re-establishes the trusted foundation on verified machines. Flux and the controllers repopulate declarations and workloads from Git. Application data requires its own recovery source. |
| Chomage API availability | Both | Bootstrap establishes installer permissions and starts the platform sync before the instance sync. Flux owns the CRD chart source and HelmRelease. Instance sync can retry during installation. Bootstrap verifies both chart digests, release generations and controller rollouts. |
| Network verification and status | Both | The CLI verifies live networking and records `Network.status.verifiedPlan` and `verifiedPlanRecordedAt` together when the fingerprint changes. The [Network controller](../applications/chomage/operator/network.go) compares the declared inputs with that fingerprint and publishes conditions. It reports external-only networks separately. The fingerprint covers [declared topology](resources/network.md#status). The CLI verifies firewall grants separately. |
| [Platform bundle digest](resources/application.md#reserved-application) | Both, by delegation | Bootstrap seeds the source and revokes delegation before a manual update. The operator can change an existing digest only with a live opt-in, a completed instance sync and effective permission. A broken operator requires [explicit recovery](recovery.md#recover-platform-delivery). |
| Health and convergence | Both | Controllers publish status and conditions. The CLI compares live Talos, Kubernetes, etcd, Flux and release observations with the trusted checkout. |

## When to run the CLI

- **An ordinary application changes.** Commit and push. The running controllers handle it.
- **A laptop gains cluster access.** Commit and push, then run `chomage`. The object can appear in Kubernetes before the firewall changes.
- **A new Chomage API ships.** Commit the new platform version and digest. Run `chomage` if updates are manual or the API requires new grants. Bootstrap can seed a missing source directly from Git.
- **The cluster is gone.** Recover the [private instance](recovery.md), restore access to external dependencies and run `chomage` against verified replacement machines.

## Outside the reconciliation loop

[`chomage init`](../infrastructure/bootstrap/scaffold/), [`chomage create`](../infrastructure/bootstrap/editor/), manual Git edits and an authorized dashboard are explicit editors. They can propose changes to Git. The selected private Registry editor proposes the first missing platform pin. Only an explicit Git edit changes an existing selection. Installation and delivery share a [read-only source](../integrations/gitaccess/source.go) that verifies the checkout and remote revision. `--validate`, `--plan`, `recovery check` and WireGuard export are inspection or recovery tools. The `kubectl` and `talosctl` wrappers run the user's requested client commands.

The chart retains historical fields and the [Tunnel API](resources/tunnel.md) for inspection. Bootstrap derives a runtime tunnel from `Network` and `NetworkMember` declarations. No controller migrates or deletes historical assignments on schema upgrade.

Git hosting, registry availability, provider lifecycle, external devices and application backups remain external responsibilities. Product workflows publish artifacts separately. No controller currently selects newer OCI versions and writes them back to Git.
