# Architecture and ownership

An instance defines the desired state in `chomage.yaml`. The product provides shared rules. The private instance holds site choices and **public** trust anchors. Credential files live outside Git. Observation files are disposable snapshots.

| Owner | Responsibilities |
|---|---|
| Operator | Trust anchors, out-of-band access, recovery material, availability of Git, DNS, S3 and registry, approval boundaries |
| `bootstrap` | Discovery, host preparation, OS, networking before Kubernetes, cluster membership and health, initial etcd bootstrap, minimal Flux controllers and Git trust binding |
| Flux | Generated applications and supporting services, routing, certificates, scoped DNS, monitoring and application backup resources |
| Specialized controllers | Child resources such as Pods owned by Deployments and TLS Secrets issued by cert-manager |

Each declarative object has a single owner. Application changes must leave host PKI and installation intact. Generated resources must be reproducible from a product revision and an instance revision. The [verification record](progress.md) distinguishes the target architecture from current capabilities.

## Reconciliation

1. Decode one bounded document. Reject extra fields, duplicate keys, aliases, invalid references, inconsistent versions and identity collisions before network access.
2. Read current state with explicit profiles and deadlines. Missing evidence leaves the state unknown. Never try another context, regenerate a key or fall back to unauthenticated maintenance after an authentication failure.
3. Calculate a deterministic plan. Distinguish blockers, prerequisites, proposed changes and convergence. An orphan needs an explicit retirement decision. An unreachable machine keeps its identity and data.
4. Isolate execution from observation. Simulations and saved observations cannot authorize writes. Revalidate target, evidence and authorization before any effect. After an interruption observe again, skip completed effects and treat missing acknowledgments as unknown.
5. Check postconditions. Protect identity and data ahead of convergence. An empty plan only covers the properties actually observed.

## Decisions

- Go supports static Linux builds, the Kubernetes ecosystem and the two target architectures from the installed toolchain. The initial dependency set consists of one YAML parser.
- Use Talos Community and Kubernetes. Start with only the Flux source and kustomize controllers. Require a resource budget for every additional controller and pin versions explicitly.
- An IP locates a machine. Compare pinned CAs, hardware, disk, node identity and the UID of `kube-system` to detect address reuse and foreign clusters. No individual check authorizes destruction.
- Use strict SSH host verification for Debian. Authenticate the maintenance endpoint independently before transmitting secrets. Stop on any ambiguity.
- Preserve default-deny filtering and an out-of-band recovery path for network changes. Establish inter-site encryption before joining hosts. Retain the control-plane taint and budget against allocatable resources.
- Recover identities from an independent copy, recover the cluster, attach Flux, then restore consistent volumes before starting applications. Keep real identities safe during recovery exercises.

## Technical references

[Talos 1.14 CLI](https://docs.siderolabs.com/talos/v1.14/reference/cli), [Talos release](https://github.com/siderolabs/talos/releases/tag/v1.14.8), [Flux 2.10 Git sources](https://v2-10.docs.fluxcd.io/flux/components/source/gitrepositories/), [Kustomization lifecycle](https://v2-10.docs.fluxcd.io/flux/components/kustomize/kustomizations/), [effective Kubernetes resource requests](https://kubernetes.io/docs/concepts/resource-management/effective-pod-requests-limits/).
