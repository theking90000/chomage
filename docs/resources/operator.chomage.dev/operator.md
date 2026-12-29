# Operator

An Operator asks Chomage to keep a distribution running inside Kubernetes. It is optional. Your services can keep running without it.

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

Declare at most one Operator. The distribution on your computer needs a single Kubernetes cluster it can reach through the declared control planes. It installs the operator in `chomage-system` and checks that one up-to-date copy is available.

The operator maintains its installation and [Flux](../../guides/cluster.md#what-flux-adds). Changing the declared image requests an update. Removing the declaration does not uninstall the operator.

## Optional identity

If supplied, the distribution on your computer unlocks the Credential and stores the private key in the Kubernetes Secret `chomage-identity`. Kubernetes makes the key available to the operator as a file. Anyone who can read that Secret has the key.

The current in-cluster distribution does not use this key to unlock your other Credentials. Leaving out `identity` avoids copying it into Kubernetes. Removing the setting later stops supplying the file but leaves the Secret in the cluster.

[Distributions](../../distributions.md) · [API definition](../../../packages/operator/crds/operators.yaml)
