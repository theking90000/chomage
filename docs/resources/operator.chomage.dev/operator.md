# Operator

Operator declares the Chomage distribution to install and maintain in Kubernetes. The target cluster supports a single Operator declaration. Its service account receives `cluster-admin`.

```yaml
apiVersion: operator.chomage.dev/v1
kind: Operator
metadata:
  name: grove
spec:
  image: ghcr.io/theking90000/chomage/operator:main
```

## spec

| Field | Type | Contract |
| --- | --- | --- |
| `image` | `string` | Required. Container image reference for the operator Deployment. Pin a digest to select an immutable build. |
| `identity` | `string` | Name of a [Credential](../credentials.chomage.dev/credential.md) containing one age private identity to provision in the cluster. |

## Installation

```text
chomage-k8s --> Operator --> Deployment
                    ^            |
                    +------------+
                  reconciliation
```

The [workstation distribution](../../distributions.md) installs the operator. The in-cluster distribution reconciles its Deployment against the Operator resource. Changing `spec.image` requests a rollout. Removing the declaration leaves the installation in place.

Supplying `spec.identity` copies the decrypted key into a Kubernetes Secret. Removing that reference unmounts the key and leaves the Secret in place.

## Flux

The in-cluster distribution maintains Flux independently of the Operator fields. Create a [GitSync](../git.chomage.dev/git-sync.md) to fetch and apply a branch over SSH.

[API definition](../../../packages/operator/crds/operators.yaml)
