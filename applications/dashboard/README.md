# Chomage dashboard

The [React frontend](frontend/README.md) and [Go backend](backend/) share one OCI image. Dashboard publishing remains paused. The [example](examples/README.md) uses the current Application and Permission resources.

## Editing boundaries

The backend connects to the [editor](../editor/README.md) with a short-lived, audience-specific ServiceAccount token. It reads the editor CA from Kubernetes on each request. The browser receives a CSRF nonce. The backend keeps credentials and editor approvals out of responses. The image contains no Git or SSH client.

- The editor lists authorized resources from one revision of main. The dashboard renders public declarations individually, excluding Keys, isolated applications and unsupported fields from YAML views. Labels like `Application/welcome.yaml` identify a resource in the UI. The editor owns Git placement and preserves surrounding documents.
- With editing enabled, an ordinary Application can change a supported scalar such as replicas, CPU, memory, image digest or message. Infrastructure declarations remain read-only. Package and version changes, privileged clients and arbitrary chart values require direct review in Git.
- **New application** starts from an existing public template. A blank namespace selects the default group. Named groups require additional editor permission. Creating a trust boundary requires bootstrap. An installed application cannot change groups in place.
- **Validate** requests an editor preview against the original revision. The backend requires exactly one change matching the reviewed resource and retains only one pending approval. Submission requires an exact match to the draft. A restart, concurrent review or upstream change may require another validation. The editor rechecks authority and the Git revision before publishing.
- Live Application conditions and Flux revisions are independent observations. Unavailable read access leaves them unknown. A successful commit records intent and never proves rollout.

## Build and verification

Run the following checks from this directory after installing frontend dependencies as described in the [frontend guide](frontend/README.md).

```sh
go test ./backend
npm --prefix frontend test
npm --prefix frontend run build
python3 chart-tests/check.py
node tests/dashboard_browser.cjs
```

The browser check uses a synthetic API with Chromium. If Playwright is installed as a standalone CLI, set `PLAYWRIGHT_MODULE="$(dirname "$(realpath "$(command -v playwright)")")"`.

[build_image.py](build_image.py) uses rootless Podman to build and check a portable OCI layout with native and emulated Linux targets. It stages the files listed in [Containerfile.dockerignore](Containerfile.dockerignore) from the Git index, expanding the CRD pattern only for [selected Applications](../../distribution/crds/owners.txt). Inspect the image offline with `python3 audit_image.py <layout> <trusted-index-digest>`.
