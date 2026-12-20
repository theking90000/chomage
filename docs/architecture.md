# Architecture and ownership

An instance is a set of [resources](resources/README.md) on one Git branch. The [loader](../configuration/intent/) checks identities, references and YAML structure together. The [transaction library](../configuration/editor/) uses source locations to preserve nearby documents, validates the proposed collection and prepares one change. The [CLI](../infrastructure/bootstrap/editor/) and [editor service](../applications/chomage/editor/) share Git publication. The [live session](../infrastructure/bootstrap/session.go) binds installation and delivery to the same read-only Git revision. [Offline comparisons](../infrastructure/bootstrap/offline.go) use synthetic observations without opening a session.

## Ownership

The [ownership matrix](ownership.md) lists responsibilities that belong to bootstrap, the cluster or both.

Bootstrap establishes trust, networking, Flux and scoped permissions. It seeds the [platform OCI source and Kustomizations](gitops.md#chomage-api-definitions) and isolates the Git writer. Flux applies API definitions and reconciles the operator, editor and updater releases from the [pinned bundle](resources/application.md).

Flux applies all instance declarations directly. Bootstrap and the [Permission controller](../applications/chomage/operator/permission.go) share [RBAC generation and comparison](../integrations/flux/source/permission.go). The controller reports differences through status. Only bootstrap changes editor grants. A separate [provisioning controller](../applications/chomage/operator/provision.go) prepares the namespace, runtime account and scoped Helm access for each ordinary Application using a trusted Registry. The [Application controller](../applications/chomage/operator/) translates ordinary Applications into HelmReleases in `chomage-apps`. Flux's Helm controller installs each release into its [dedicated application namespace](resources/application.md#workload-identity). See the [reconciliation flow](gitops.md#ownership) for how each controller detects changes.

The [updater](../applications/chomage/updater/) observes registries and [UpdatePolicies](resources/update-policy.md). It proposes changes to exact Application pins through the editor. Delivery still follows Git, so a replacement cluster can use the committed pins without rediscovering releases.

## Management and cluster networking

[Machine](resources/machine.md) names a host. Its optional `spec.provisioning.address` supplies the Debian SSH target. [NetworkMember](resources/network-member.md) attaches a machine or external peer to a [Network](resources/network.md). [ClusterMember](resources/cluster-member.md) assigns a Kubernetes role. Each control plane with a WireGuard endpoint provides a direct recovery path. The last usable address in the management subnet belongs to the recovery peer.

The [workstation management transport](../infrastructure/networking/management/) uses an in-process network stack. A temporary loopback proxy passes native TLS streams to the selected private control plane on TCP 50000 or 6443. The workstation probes declared WireGuard paths and issues the temporary client profile for a reachable control plane. Talos can proxy requests to other nodes over the management network. The native clients still verify the certificates. Only those clients receive the proxy settings. No host routing changes, Git credentials in the proxy, DNS resolution or persistent tunnel device are needed.

With multiple control planes, nodes use `https://api.chomage.invalid:6443`. Talos static host entries resolve that name to the control planes' private addresses. New connections can try another server independently of CoreDNS or a workstation. Bootstrap preserves the verified service account issuer when updating the endpoint. The issuer identifies tokens and can still contain an older server address.

Talos owns the WireGuard interfaces. Changing them on an installed machine requires [Talos administrator access](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/system/services/machined.go#L50-L60). Only the trusted workstation holds this authority. The Network controller [reports the last verification](resources/network.md#status) using encrypted declarations.

## Identity and interruption

At init each long-lived platform identity gets a [Key resource](resources/key.md). The first Debian SSH exchange presents the server key before authentication. An independent pin mitigates interception on first use. A second signed exchange must match the accepted key. Bootstrap discovers hardware in memory. It verifies the published revision, machine configuration, guest inventory and boot before the approved destructive handoff. [Debian boot selection](../infrastructure/machines/debian/README.md#boot-method) prefers one GRUB boot with a temporary WireGuard peer. Chomage sends the installation configuration through that peer after checking the new boot. The kexec fallback carries the configuration in an anonymous RAM image.

The CLI derives CA fingerprints from signers and observes the system UID through Kubernetes. It stores no progress in the checkout. Ambiguous observations stop the affected operation. Bootstrap stores the operator age identity in a Kubernetes Secret. The Application controller currently needs no access to that Secret.

Recovery starts outside the cluster using the trusted repository and the master password. Only scoped operational identities may be supplied to a workload. See [recovery](recovery.md), [networking](../infrastructure/networking/) and [verification status](progress.md).

## Technical references

The pinned [Talos CLI](https://docs.siderolabs.com/talos/v1.14/reference/cli), [Talos release](https://github.com/siderolabs/talos/releases/tag/v1.14.8), [Flux Git sources](https://v2-10.docs.fluxcd.io/flux/components/source/gitrepositories/), [Kustomization lifecycle](https://v2-10.docs.fluxcd.io/flux/components/kustomize/kustomizations/) and [Kubernetes resource requests](https://kubernetes.io/docs/concepts/resource-management/effective-pod-requests-limits/) define the external interfaces.
