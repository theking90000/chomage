# Chomage dashboard

The [React frontend](frontend/README.md) and [Go backend](backend/) ship as one OCI image. The [Helm chart](chart/README.md) runs it in Kubernetes, accessible by a local port forward. The [Application example](examples/README.md) selects the chart package and version and pins the image by digest.

The [platform](chart/README.md#platform-contract) provisions access in an isolated namespace. The dashboard reads the active Flux binding and fetches the instance's `main` branch using a pinned SSH reader. With a separate writer it can validate and publish one reviewed file per commit. It never runs bootstrap, applies Kubernetes resources or writes to the cluster. A change to a watched path can trigger Flux reconciliation.

## Editing boundaries

- A repository may use any ordinary relative `.yaml` paths. A stream can contain multiple documents separated by `---`. The dashboard identifies each `chomage.dev/v1` resource by `kind` and `metadata.name` and links to the original file.
- The backend checks the entire instance with the shared intent decoder. The editor receives a file only if every document is a public Cluster, Machine, RetiredMachine or Application. A Keyring, unrecognized application field or suspected credential withholds the entire stream. Mixed streams remain editable in Git. For browser editing, keep public resources in a separate file from the Keyring.
- Web edits preserve cluster settings, machine identity, provisioning, membership, package and version pins, permission fields and image repository. Supported public changes include image digests, CPU and memory requests and limits, replicas, machine placement and messages. The server checks existing values and the shape of the document. It does not execute Helm or prove that a new image exists.
- **New application** creates one document at an unused path. Choose an existing public template without Git or registry credentials. The backend verifies the package, version and protected value set against the approved instances in Git. Copying an Application carries no platform grants. Review new package pins directly in Git and provision access separately.
- A draft stays in browser memory. Validation makes no Git changes. The final submission fetches `main` again, checks the base revision, validates the candidate tree, pushes without force and verifies the remote head with the reader.
- The backend uses a disposable, shallow bare repository with a 32 MiB tracked-content limit, at most 4,096 entries up to 12 MiB of YAML streams and at most 4 MiB of selected public files. Keep large archives outside the instance Git repository.

## Build the image

Run these commands from the product repository root. The [Containerfile](Containerfile) pins multi-architecture indexes for Node, Go and Alpine. The runtime contains the compiled server, static assets, Git and the OpenSSH client. Alpine packages resolve at build time. Pin the resulting image digest in each instance. No Node runtime is required in the pod.

```sh
podman build \
  --ignorefile applications/dashboard/Containerfile.dockerignore \
  --file applications/dashboard/Containerfile \
  --tag localhost/chomage-dashboard:development .
```

The [build context allowlist](Containerfile.dockerignore) excludes Git metadata, caches, local profiles, installed dependencies and unrelated applications. Keep it in sync when adding source files. For an architecture-specific build, add `--platform linux/amd64` or `--platform linux/arm64` on a native or emulation-enabled builder. The command creates a local image only.

## Test locally

The test suite uses Linux, Go 1.26, Node.js matching [package.json](frontend/package.json), npm, Git, Playwright, Chromium, Helm, Python and PyYAML. Populate the Go and npm caches before an offline run. Set `GOMODCACHE` if your modules live outside the repository cache.

```sh
export GOMODCACHE="${GOMODCACHE:-$PWD/.cache/go-mod}"
export GOCACHE="${GOCACHE:-$PWD/.cache/go-build}"
export npm_config_cache="$PWD/.cache/npm"
go mod download
npm --prefix applications/dashboard/frontend ci --ignore-scripts
```

With those dependencies present, run the checks without fetching packages.

```sh
GOPROXY=off GOTOOLCHAIN=local go test -race -count=1 ./applications/dashboard/backend
npm --offline --prefix applications/dashboard/frontend test
python3 applications/dashboard/chart-tests/check.py
node applications/dashboard/tests/dashboard_browser.cjs
```

The [browser test](tests/dashboard_browser.cjs) uses a locally installed Playwright module and its Chromium by default. If Playwright is installed as a standalone npm CLI and Chromium is supplied by the operating system, use this equivalent invocation.

```sh
PLAYWRIGHT_MODULE="$(dirname "$(realpath "$(command -v playwright)")")" \
CHROMIUM="$(command -v chromium-browser)" \
node applications/dashboard/tests/dashboard_browser.cjs
```

Keep loopback port 8080 free for the test. It builds both components, starts the real backend in read-only and editable modes against a temporary bare Git repository, and blocks browser requests outside the local origin. It checks mobile navigation, denied access changes, a concurrent Git update, draft retention and one-file commits to an application and the dashboard image digest, plus creation at a custom path. It deletes its temporary fixture when finished. No cluster, deploy key, remote repository or public endpoint is used.
