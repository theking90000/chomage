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
3. Run `chomage add git-watch` again. Choose the GitSync, provider,
   Credential, Edge and a dedicated hostname. Accept the stable public
   path or enter your own. Review the HTTPS URL before committing.
4. If the Credential is missing, confirm sharing with the cluster operator
   and unlock your identity. Paste a dedicated secret from your password
   manager at the hidden prompt. For GitHub with `gh` installed, press
   Enter to generate a secret instead. Both identities can decrypt it.
   The wizard commits the encrypted Credential alongside GitWatch.
5. For a GitHub.com GitSync with `gh` installed, the interactive wizard
   asks after the local commit whether to register the push webhook.
   Check the repository, URL and Credential before approving. The CLI
   passes the secret to `gh api` over standard input. Push your commit
   and verify delivery once Ingress is ready.

Registration defaults to no. To retry, run `chomage add git-watch` with
the same GitSync and watch name. This also works for a generated secret
if you declined registration. Existing hooks at the URL are left alone.
For manual registration, use a secret you have saved separately.

Restrict GitWatch writes to trusted administrators. They can request
credentials and publish routes. In `flux-system`, the application service
account can read GitRepositories and read, create, update and delete
Secrets, Receivers and HTTPRoutes.

GitWatch checks that the current GitSync controls the GitRepository of
the same name. If either disappears or is terminating, ownership changes,
or the GitSync and webhook use the same Credential, GitWatch removes its
HTTPRoute, Receiver and Secret in that order. It recreates them when the
requirements are met again. Failed API reads leave existing resources in
place. Check `status.reason` for the affected operation.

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
The CLI defaults to `/git/<watch-name>` with dots replaced by hyphens.
GitWatch rewrites this exact path to the current Flux Receiver path. Omit `path` in YAML to
expose the generated path directly. In that case update the provider URL
after rotating the token. Automatic registration requires a fixed path.

## Manual setup and verification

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
