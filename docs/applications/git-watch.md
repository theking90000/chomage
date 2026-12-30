# GitWatch

GitWatch lets a GitHub or GitLab push prompt Flux to fetch an existing
[GitSync](../resources/git.chomage.dev/git-sync.md). GitSync still selects
the branch and polls on its own schedule. Webhook delivery grants no write
access to Git.

## Install

1. Check that Flux runs `notification-controller` and exposes the
   `webhook-receiver` Service in `flux-system`. Set up
   [Ingress](ingress/README.md) with a reachable Edge, DNS and HTTPS.
2. Run `chomage add git-watch`, review and push the Package commit.
   Wait for `kubectl get crd gitwatches.git.chomage.dev` to succeed.
3. Generate a dedicated random secret in a password manager. Use
   `chomage credential add` to encrypt a file containing just the secret
   without a trailing newline. Share it with the cluster operator. Keep
   the plaintext outside Git and remove the temporary file after use.
4. Run `chomage add git-watch` again to declare a watch using that
   Credential. Review and push the commit.

Restrict GitWatch writes to trusted administrators. They can request
credentials and publish routes. The application service account can read,
create and update Secrets, Receivers and HTTPRoutes in `flux-system`.

## Example

```yaml
apiVersion: git.chomage.dev/v1
kind: GitWatch
metadata:
  name: production
spec:
  gitSync: prod-sync
  provider: github
  credentials: prod-webhook
  ingress:
    edge: internet
    domain: hooks.example.com
    path: /git/production
```

Use a dedicated hostname per watch. Ingress assigns one route per host.
A custom exact path requires Gateway API URLRewrite support. GitWatch
rewrites that path to the current Flux Receiver path. Omit `path` to
expose the generated path directly. In that case update the provider URL
after rotating the token.

## Connect the provider

Check `kubectl get gitwatch production -o yaml`. Once `status.ready` is
true for the current generation, register `status.url` in the repository
webhook settings. Use HTTPS with certificate verification, select push
events and supply the same secret. Choose JSON for GitHub. For GitLab use
`provider: gitlab` and the secret token field.

Readiness reflects Flux and route conditions. Verify external delivery
by pushing to the tracked branch and checking the provider delivery log
and `kubectl -n flux-system get gitrepository prod-sync`. Inspect the
Receiver and HTTPRoute named `git-watch-<GitWatch UID>` in `flux-system`
if pending. The operator fills the Secret's token from the Credential.
Flux checks the token every minute.

## Remove

Disable the provider webhook and remove the declaration from Git. GitSync
does not prune, so also delete the live GitWatch. Kubernetes garbage
collects its Secret, Receiver and HTTPRoute. GitSync and the encrypted
Credential remain independent. Uninstalling the application alone leaves
existing routes in place.

[API definition](../../applications/git-watch/chart/crds/gitwatches.yaml)
