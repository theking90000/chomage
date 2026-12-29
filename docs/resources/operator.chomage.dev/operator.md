# Operator

An Operator asks Chomage to keep a distribution running inside Kubernetes.

**The operator has full administrative access to the cluster.** Choose an image you trust. Use an exact image digest if you want to control precisely which build runs.

```yaml
apiVersion: operator.chomage.dev/v1
kind: Operator
metadata:
  name: grove
spec:
  image: ghcr.io/theking90000/chomage/operator:main
```

| Field | What to supply |
| --- | --- |
| `image` | The container image for the distribution. The example uses a tag that can change over time. |
| `identity` | Optional name of a [Credential](../credentials.chomage.dev/credential.md) containing one age private identity. |

## Installation

One Operator describes the installation for a cluster. Changing its image selects a new build. Removing the declaration leaves the installation in place.

Only supply an identity if you intend to share that key with the cluster. Removing the reference later leaves the stored key in Kubernetes.

## Flux

Flux can keep selected resources in Kubernetes in sync with a Git repository. You choose the repository, grant access and select the files to follow separately.

```text
Operator --> installs Flux

Repository --> Flux --> Kubernetes
```

[Distributions](../../distributions.md) · [API definition](../../../packages/operator/crds/operators.yaml)
