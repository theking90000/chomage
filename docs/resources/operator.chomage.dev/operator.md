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

The identity Secret is optional at Pod startup. Kubernetes can start the operator while the Secret or its selected key is missing. On each pass the operator reads the mounted age identity once and supplies it to GitSync through the reconciliation context. It picks up a newly projected or rotated key on a later pass without a restart.

If the key is missing or invalid, GitSync runs without decryption access. Other reconcilers keep running with their own permissions. The Pod’s ServiceAccount supplies Kubernetes API access independently of the age identity.

## Flux

The in-cluster distribution maintains Flux independently of the Operator fields. Create a [GitSync](../git.chomage.dev/git-sync.md) to fetch and apply a branch over SSH.

[API definition](../../../packages/operator/crds/operators.yaml)
