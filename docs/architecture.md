# Architecture and ownership

An instance is a set of [resources](resources/README.md) on one Git branch. The [loader](../configuration/intent/) checks identities, references and YAML structure together. The [editor](../infrastructure/bootstrap/editor/) uses source locations to preserve nearby documents, validates the proposed collection and publishes one approved diff. The [live session](../infrastructure/bootstrap/session.go) binds installation and delivery to the same read-only Git revision. [Offline comparisons](../infrastructure/bootstrap/offline.go) use synthetic observations without opening a session.

## Ownership

The [ownership matrix](ownership.md) lists responsibilities that belong to bootstrap, the cluster or both.

Bootstrap establishes trust, networking, Flux and scoped permissions. It seeds the [platform OCI source and Kustomization](gitops.md#chomage-api-definitions) and handles any [repository access grant](resources/README.md#repositoryapplication). Flux reconciles the two platform releases from the [pinned bundle](resources/application.md#reserved-application).

Flux applies Chomage resources directly. The [Application controller](../applications/chomage/operator/) translates ordinary Applications into HelmReleases in the workload namespace. Flux's Helm controller manages the resulting releases. See the [reconciliation flow](gitops.md#ownership) for how each controller detects changes.

## Management and cluster networking

[Machine](resources/machine.md) has one address for Debian SSH. [NetworkMember](resources/network.md) attaches a machine or external peer to a Network. ClusterMember assigns Kubernetes roles separately. Declare a WireGuard endpoint on each control plane that should provide a direct recovery path. It reserves the last usable address for the recovery peer.

The [workstation management transport](../infrastructure/networking/management/) uses an in-process network stack. A temporary loopback proxy passes native TLS streams to the selected private control plane on TCP 50000 or 6443. The workstation probes declared WireGuard paths and issues the temporary client profile for a reachable control plane. Talos can proxy requests to other nodes over the management network. The native clients still verify the certificates. Only those clients receive the proxy settings. No host routing changes, Git credentials in the proxy, DNS resolution or persistent tunnel device are needed.

## Identity and interruption

At init each long-lived platform identity gets a [Key resource](resources/key.md). The first Debian SSH exchange presents the server key before authentication. An independent pin mitigates interception on first use. A second signed exchange must match the accepted key. Bootstrap discovers hardware in memory. It verifies the published revision, machine configuration, guest inventory and boot before the approved destructive handoff. [Debian boot selection](../infrastructure/machines/debian/README.md#boot-method) prefers one GRUB boot with a temporary WireGuard peer. Chomage sends the installation configuration through that peer after checking the new boot. The kexec fallback carries the configuration in an anonymous RAM image.

The CLI derives CA fingerprints from signers and observes the system UID through Kubernetes. It stores no progress in the checkout. Ambiguous observations stop the affected operation. Bootstrap stores the operator age identity in a Kubernetes Secret. The Application controller currently needs no access to that Secret.

Recovery starts outside the cluster using the trusted repository and the master password. Only scoped operational identities may be supplied to a workload. See [recovery](recovery.md), [networking](../infrastructure/networking/) and [verification status](progress.md).

## Technical references

The pinned [Talos CLI](https://docs.siderolabs.com/talos/v1.14/reference/cli), [Talos release](https://github.com/siderolabs/talos/releases/tag/v1.14.8), [Flux Git sources](https://v2-10.docs.fluxcd.io/flux/components/source/gitrepositories/), [Kustomization lifecycle](https://v2-10.docs.fluxcd.io/flux/components/kustomize/kustomizations/) and [Kubernetes resource requests](https://kubernetes.io/docs/concepts/resource-management/effective-pod-requests-limits/) define the external interfaces.
