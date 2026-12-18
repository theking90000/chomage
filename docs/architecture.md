# Architecture and ownership

An instance is a set of versioned resources. File organization is an operator choice. The same kind and name always identify the same object. The [loader](../configuration/intent/) rejects duplicate identities, invalid references, unknown fields and ambiguous YAML before any action. Source locations are tracked independently so updates can preserve adjacent documents.

## One authority per operation

| Owner | Scope |
|---|---|
| Instance repository | Desired state, public identity pins and encrypted recovery material |
| Operator | Master password, initial Git and provider access, decisions that authorize destructive actions |
| Bootstrap | Host discovery, pre-cluster networking, OS installation, platform identity, control plane bring-up, Flux installation and binding |
| Flux | Continuous source synchronization and application of the product's generic translation |
| Helm and other controllers | Chart rendering and reconciliation of the child objects they own |
| Dashboard | Optional view of Git and live evidence, with reviewed commits to the same branch |

No application list is compiled into bootstrap. An application is a package, a pinned version and chart-specific values. The [translation](gitops.md) runs inside standard Flux. The product owns Helm charts, images, RBAC and mapping rules. This design keeps the public resource contract independent of deployment mechanics.

## Management and cluster networking

A Machine has one management address. The optional [Tunnel](resources/tunnel.md) names the control plane, the common UDP destination and the private address pool. Keeping that topology in one resource lets an administrator review the effect on the entire cluster without repeating it on every machine. The address and public key for each enrolled peer stay in that resource. The matching private key is bound to the hardware UUID inside the encrypted Keyring.

The host network comes up before Kubernetes. Operator clients continue to reach the original management address. Kubernetes node addresses and etcd listeners are checked against the tunnel, independently of physical reachability. [Talos multihoming](https://docs.siderolabs.com/talos/v1.14/networking/multihoming) and its [ingress firewall](https://docs.siderolabs.com/talos/v1.14/networking/ingress-firewall) define the underlying controls. Live NAT, forwarding and provider anti-spoofing remain separate verification steps.

## Identity and interruption

An address is a locator. The initial Debian connection requires independent host authentication. Hardware UUID, MAC, firmware, system disk and exact capacity must agree on subsequent observations. The maintenance endpoint has a different identity. Verify its public key fingerprint through the provider console before sending machine credentials.

The platform's public CA pins precede its Kubernetes identity. A pending installation is ineligible for ordinary reconciliation. The protected Keyring binds its stage, machine and platform inputs. A trusted Kubernetes API supplies the `kube-system` UID. It stays fixed as workers join. A queued Machine has no credentials, routes or firewall grants. Bootstrap enrolls one at a time, verifies existing peers and confirms the new boot through both Talos and Kubernetes. Ordinary reconciliation resumes once all machines are bound. A timeout is inconclusive. An unknown write result never justifies a repeated disk install or a second etcd bootstrap.

Recovery starts outside the cluster using the trusted repository and the operator's recovery secret. Only scoped operational identities may be supplied to a workload. See [recovery](recovery.md), [networking](../infrastructure/networking/) and [verification status](progress.md).

## Technical references

The pinned [Talos CLI](https://docs.siderolabs.com/talos/v1.14/reference/cli), [Talos release](https://github.com/siderolabs/talos/releases/tag/v1.14.8), [Flux Git sources](https://v2-10.docs.fluxcd.io/flux/components/source/gitrepositories/), [Kustomization lifecycle](https://v2-10.docs.fluxcd.io/flux/components/kustomize/kustomizations/) and [Kubernetes resource requests](https://kubernetes.io/docs/concepts/resource-management/effective-pod-requests-limits/) define the external interfaces.
