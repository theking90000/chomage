# GitWatch CRD

A [GitWatch](README.md) exposes a push webhook for one GitSync. Use a separate operator-readable Credential for the webhook token. Restrict writes to administrators trusted to expose routes and request credentials.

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

## Availability

GitWatch checks that the current GitSync controls the GitRepository of
the same name. If either disappears or is terminating, ownership changes,
or the GitSync and webhook use the same Credential, GitWatch removes its
HTTPRoute, Receiver and Secret in that order. It recreates them when the
requirements are met again. Failed API reads leave existing resources in
place. Check `status.reason` for the affected operation.

Readiness covers Flux and route conditions. External reachability and provider registration are separate.

[API definition](../../../applications/git-watch/chart/crds/gitwatches.yaml)

## GitWatch field reference

`git.chomage.dev/v1` · Cluster scope · `gitwatches`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `gitSync` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` |
| `provider` | string | Required · `github`, `gitlab` |
| `credentials` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` |
| `ingress` | object | Required |
| `ingress.edge` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` |
| `ingress.domain` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` |
| `ingress.path` | string | Optional · max length `1024` · pattern `^(/[a-zA-Z0-9_-]+)+$` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `observedGeneration` | integer | format `int64` |
| `ready` | boolean | — |
| `reason` | string | — |
| `url` | string | — |
