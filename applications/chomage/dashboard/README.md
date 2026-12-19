# Chomage dashboard

The [React frontend](frontend/README.md) and [Go backend](backend/) ship as one OCI image. The [Helm chart](chart/README.md) runs it in Kubernetes, accessible by a local port forward. The [RepositoryApplication example](examples/README.md) selects the chart package and version and pins the image by digest.

The [platform](chart/README.md#platform-contract) provisions access in an isolated namespace. The dashboard reads the active Flux binding and fetches the instance's `main` branch using a pinned SSH reader. With a separate writer it can validate and publish one reviewed file per commit. It never runs bootstrap, applies Kubernetes resources or writes to the cluster. A change to a watched path can trigger Flux reconciliation.

## Editing boundaries

- A repository may use any ordinary relative `.yaml` paths. A stream can contain multiple documents separated by `---`. The dashboard identifies each `chomage.dev/v1` resource by `kind` and `metadata.name` and links to the original file.
- The backend checks the entire instance with the shared intent decoder. The editor receives a file only if every document is a public Cluster, Machine, RetiredMachine, Application or RepositoryApplication. A Key, unrecognized application field or suspected credential withholds the entire stream. Mixed streams remain editable in Git. For browser editing, keep public resources in a separate file from the Key.
- Web edits preserve cluster settings, machine identity, provisioning, membership, package and version pins, permission fields and image repository. Ordinary applications allow changes to image digests, CPU and memory requests and limits, replicas, machine placement and messages. The isolated repository client permits sizing changes and locks its own image, chart, placement and access. The server checks existing values and the shape of the document. It does not execute Helm or prove that a new image exists.
- **New application** creates one document at an unused path. Choose an existing public template without Git or registry credentials. The backend verifies the package, version and protected value set against the approved instances in Git. Copying an Application carries no platform grants. Review new package pins directly in Git and provision access separately.
- A draft stays in browser memory. Validation makes no Git changes. The final submission fetches `main` again, checks the base revision, validates the candidate tree, pushes without force and verifies the remote head with the reader.
- The backend uses a disposable, shallow bare repository with a 32 MiB tracked-content limit, at most 4,096 entries up to 12 MiB of YAML streams and at most 4 MiB of selected public files. Keep large archives outside the instance Git repository.

## Build the image

From a reviewed product checkout, run [build_image.py](build_image.py) with Linux, Git, Python 3.11+, rootless Podman 5 and a static QEMU executable for the other architecture. An AMD64 workstation needs `qemu-aarch64-static`. An ARM64 workstation needs `qemu-x86_64-static`. Choose a new output directory. The command creates local tags under `localhost/chomage-dashboard:packaging-…` and a portable OCI layout containing a single named `dashboard` index for Linux AMD64 and ARM64. It never publishes images.

```sh
mkdir -p .cache
python3 applications/chomage/dashboard/build_image.py .cache/dashboard.oci
```

The [allowlist](Containerfile.dockerignore) selects regular files from the **Git index** into a private staging directory. Review staged edits first. Unstaged edits, untracked files, Git metadata, local dependencies and credential directories stay outside the build context. Add exact paths to the allowlist when adding source files.

The [Containerfile](Containerfile) runs Node and Go natively and cross-compiles the Go server. All base images are pinned by digest. The first build reads public dependencies from Docker Hub, npm, the Go module proxy and Alpine. Each Alpine target supplies its own trusted package keys. The complete [AMD64](Containerfile.amd64.sha256) and [ARM64](Containerfile.arm64.sha256) package sets must match their SHA-256 locks. If the Alpine repository changes, review the new signed packages and refresh both locks before rebuilding. `--offline` requires warmed Podman layers. `--no-cache` rebuilds every stage to check reproducibility on the same toolchain.

Both images must pass the loopback health probe, page and asset retrieval, temporary Git initialization and SSH startup as UID 65532 with a read-only root, no capabilities and no external network. Only the foreign smoke test mounts a private copy of QEMU. The build requires no binfmt registration. User-mode emulation checks individual binaries but cannot exercise nested foreign process launches on a host without binfmt. The smoke tests use no cluster credentials or Git remote.

Keep the printed **Index** digest separately. It identifies the compressed multi-architecture image, which can differ from Podman's local IDs. To check a transferred layout offline, supply that trusted digest to [audit_image.py](audit_image.py).

```sh
python3 applications/chomage/dashboard/audit_image.py .cache/dashboard.oci "$INDEX_DIGEST"
```

The audit verifies all descriptors and layer hashes, both executable architectures, the entrypoint and the runtime user without running the image. An independent check is `skopeo inspect --raw oci:.cache/dashboard.oci:dashboard | sha256sum`. Before using the digest in a RepositoryApplication, confirm the registry serves the same index.

## Test locally

The test suite uses Linux, Go 1.26, Node.js matching [package.json](frontend/package.json), npm, Git, Playwright, Chromium, Helm, Python and PyYAML. Populate the Go and npm caches before an offline run. Set `GOMODCACHE` if your modules live outside the repository cache.

```sh
export GOMODCACHE="${GOMODCACHE:-$PWD/.cache/go-mod}"
export GOCACHE="${GOCACHE:-$PWD/.cache/go-build}"
export npm_config_cache="$PWD/.cache/npm"
go mod download
npm --prefix applications/chomage/dashboard/frontend ci --ignore-scripts
```

With those dependencies present, run the checks without fetching packages.

```sh
GOPROXY=off GOTOOLCHAIN=local go test -race -count=1 ./applications/chomage/dashboard/backend
npm --offline --prefix applications/chomage/dashboard/frontend test
python3 applications/chomage/dashboard/chart-tests/check.py
node applications/chomage/dashboard/tests/dashboard_browser.cjs
```

The [browser test](tests/dashboard_browser.cjs) uses a locally installed Playwright module and its Chromium by default. If Playwright is installed as a standalone npm CLI and Chromium is supplied by the operating system, use this equivalent invocation.

```sh
PLAYWRIGHT_MODULE="$(dirname "$(realpath "$(command -v playwright)")")" \
CHROMIUM="$(command -v chromium-browser)" \
node applications/chomage/dashboard/tests/dashboard_browser.cjs
```

Keep loopback port 8080 free for the test. It builds both components, starts the real backend in read-only and editable modes against a temporary bare Git repository, and blocks browser requests outside the local origin. It checks mobile navigation, denied access changes, a concurrent Git update, draft retention and one-file commits to an application and the dashboard memory request, rejection of changes to its own code and permissions, plus creation at a custom path. It deletes its temporary fixture when finished. No cluster, deploy key, remote repository or public endpoint is used.
