# Reconciliation ownership

A single declaration can require several changes. For example, Flux applies a [Permission](../docs/resources/editor/permission.md), the Permission controller checks the grant and the CLI changes it. This table identifies who can write each part.

| Effect | Who checks it | Who makes the change |
| --- | --- | --- |
| [Edits to the instance repository](../docs/cli/create.md) | The CLI or editor validates the proposed collection and checks the Git revision | You, the CLI on approval, or the editor on an authorized request |
| Credentials and recovery identities | The CLI checks the encrypted [Keys](../docs/resources/core/key.md) | The CLI creates credentials during initialization or an explicit edit |
| [Delivery of an opaque Key](../docs/resources/core/key.md#delivery-to-an-application) | Bootstrap checks the ciphertext revision, approved package, Application UID and consumer readiness | Bootstrap owns the restricted namespace, immutable Secret, consumer Pod and scheduling gate. The kubelet mounts the Secret and reports readiness. The administrator revokes the provider credential |
| [Machine enrollment](../docs/cli/install.md) | The CLI verifies the published revision, hardware, installed system and cluster identity | The CLI installs Talos after disk approval and initializes the first control plane only after verifying that etcd is empty |
| Additional cluster members | The CLI checks node identity, membership and quorum | The CLI prepares each join. Talos joins the existing cluster |
| [Failed control plane replacement](../docs/cli/replace-control-plane.md) | The CLI verifies the failed voter, its replacement and the two surviving voters | The CLI removes the fenced voter and stale Node after explicit approval |
| [Retired machines](../docs/resources/core/retired-machine.md) | The CLI checks that the name and hardware UUID are absent | The administrator withdraws the machine before declaring it retired |
| [WireGuard peers and routes](../docs/resources/networking/network-member.md) | The CLI verifies managed interfaces and records the last verified plan | The CLI applies machine configuration through Talos. Device owners install exported configurations |
| Network status | The Network controller compares declared topology with the last verified plan | The Network controller writes conditions. The CLI writes the verification record |
| [Relay selection](../docs/cli/watch.md) | The watchers probe indirect paths | The workstation watcher can change managed routes. The external watcher can change its own interface |
| [Cluster API reachability](../docs/resources/networking/cluster-access.md) | The CLI checks the host firewall | The CLI applies firewall changes through Talos |
| Control plane and DNS memory requests | The CLI checks capacity and existing settings | The CLI adjusts recognized configurations |
| Flux installation and platform trust | The CLI verifies source, identity, ownership and privileges | The CLI reconciles Flux, sources, syncs, credentials, admission policies and delegated permissions |
| [Git and OCI artifacts](../docs/integrations/flux.md) | Flux checks the configured revisions and digests | Flux fetches the artifacts |
| [Resource definitions supplied by Applications](../docs/resources/core/application.md#resources-supplied-by-an-application) | The Application controller checks the selected digest and Flux status | The Application controller maintains an OCIRepository and Kustomization. Flux applies the definitions without pruning them |
| [Private upstream CRDs](../integrations/flux/delivery/upstream.md) | Bootstrap verifies the pinned chart, Application UID, ownership and established API | The CLI installs or upgrades a reviewed definition after terminal approval and retains it on withdrawal |
| Distribution resource definitions and component releases | Flux checks the pinned bundle. The CLI verifies rollout | Flux applies definitions without pruning, then the component HelmReleases |
| Access to resources supplied by Applications | The access controller checks Registry approval, Application identity and established definitions in the Flux inventory | The access controller reconciles grants for Flux and isolated providers in `chomage-apps` |
| Instance declarations in Kubernetes | Flux compares the cluster with the Git revision | Flux applies and prunes the declared resources |
| [Registry approval](../docs/resources/core/registry.md) | The CLI checks unclaimed API groups. The updater checks approval and credentials and reports status | The CLI approves the source and exact delegated packages, reconciles each delegated Flux installer and supplies or withdraws credentials |
| [Workload namespaces and installers](../docs/resources/core/application.md#application-isolation) | The access controller checks placement and identities | The access controller reconciles namespaces and grants. It retires obsolete grants after uninstall and retains the namespace. Data retention depends on the chart and storage |
| Application HelmRelease | The operator checks the Application, Registry, installer and any referenced Machine | The operator maintains the owned HelmRelease. Kubernetes collects it when the Application is removed |
| Helm release and workload resources | Flux checks the release and its resources | Flux uses Helm to install, upgrade, repair or uninstall the release |
| Application status | The operator checks the HelmRelease or the platform rollout | The operator writes the Application conditions |
| [Application updates](../docs/resources/updater/update-policy.md) | Flux selects the tag and digest. The updater verifies release metadata and reports policy status | The updater maintains the ImageRepository and ImagePolicy. The editor commits authorized pin changes |
| [Platform publication](../docs/resources/updater/update-policy.md#platform-authority) | The updater checks the automatic UpdatePolicy against Git before requesting a new pin | The CLI grants the updater patch access to `Application/chomage` through the editor while an automatic UpdatePolicy includes `chomage` |
| [Platform source digest](../docs/cli/update-chomage.md) | The CLI and operator check the source against the selected release | The CLI sets the initial digest. The operator can change it only with explicit delegation |
| [Additional runtime reads](../docs/resources/core/application.md#additional-runtime-access) | Bootstrap approves the Registry limits. The access controller verifies the resolved manifest, release, UID, account and declaration APIs. Admission holds the release while a grant exists | The access controller maintains delegated read Roles and bindings. The CLI owns individually approved grants for Registries without delegated reads |
| [Editor grants](../docs/resources/editor/permission.md) | The Permission controller compares grants and reports differences. The editor checks each request | The CLI grants and revokes access |
| [Kubernetes client access](../docs/resources/core/kubernetes-access.md) | The CLI verifies grants against the live identity | The CLI reconciles grants. Explicit export issues a client certificate |
| Workload lifecycle | Kubernetes observes Pods and their controllers | Kubernetes schedules and maintains workloads |
| Host network and node services | Talos observes the host | Talos applies machine configuration and runs node services |
