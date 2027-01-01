# GitWatch

GitWatch lets a GitHub or GitLab push prompt Flux to fetch an existing
[GitSync](../../resources/git.chomage.dev/git-sync.md). GitSync still selects
the branch and polls on its own schedule. Webhook delivery grants no write
access to Git.

## Installation

```sh
chomage add git-watch
```

Use the [official repository and chart digest](../README.md#declare-a-package-in-yaml) for the YAML alternative.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: git-watch
spec:
  repositoryRef: {name: official}
  chart: git-watch
  digest: "sha256:<64 hexadecimal characters>"
```

[GitWatch](git-watch.md) requires an existing GitSync and an [Ingress](../ingress/README.md) endpoint with publicly reachable HTTPS. Run `chomage add git-watch` again to select the GitSync, provider, webhook credential, Edge and a dedicated hostname.

Use a separate webhook secret shared with the operator. For GitHub.com, the interactive CLI can generate a secret and offer to register the webhook through `gh`. Review the destination before approving. Repeat the command with the same watch name to retry. Existing hooks at the URL remain unchanged.

## Provider registration

For manual registration, preserve a copy of the secret. When the current generation reports `status.ready: true`, use `status.url` with HTTPS verification and select push events. Choose JSON for GitHub or the secret token field for GitLab. Check the provider's delivery log after a push. Branch polling continues independently.

## Remove

Disable the provider webhook and remove the declaration from Git. Flux
prunes the GitWatch on the next successful sync. Kubernetes garbage
collects its Secret, Receiver and HTTPRoute. GitSync and the encrypted
Credential remain independent. Uninstalling the application alone leaves
existing routes in place.
