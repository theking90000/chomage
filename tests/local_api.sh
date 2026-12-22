#!/usr/bin/env bash
# Opt in with tests/local_api.sh --download. Subsequent runs need no network.
# Linux amd64, unprivileged user namespaces, bwrap (tested on 0.12.0), Go modules
# already cached, curl (only for --download), GNU tar and coreutils.
# Tests real admission, RBAC and the delivery guard with synthetic Git
# revisions and Flux status writes. No node, cluster or credentials required.
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")/.."
[[ $(uname -sm) == 'Linux x86_64' && $EUID != 0 ]] || {
    echo "Run as an unprivileged Linux amd64 user." >&2
    exit 1
}
if (( $# > 1 )) || [[ $# == 1 && $1 != --download ]]; then
    echo "Usage: tests/local_api.sh [--download]" >&2
    exit 1
fi
command -v bwrap >/dev/null || { echo "Bubblewrap required." >&2; exit 1; }
cache=.cache/local-api
[[ ! -L .cache && ! -L "$cache" ]]
mkdir -p "$cache"
tools=$(mktemp -d "$cache/run-XXXXXXXX")
trap 'rm -rf -- "$tools"' EXIT

# Public SHA-256 files are alongside the Kubernetes binaries, in etcd's
# SHA256SUMS and in flux_2.10.2_checksums.txt. Never trust a stale cache.
download=${1:-}
artifact() {
    local file="$cache/$1" hash=$2 url=$3
    if [[ ! -e $file && $download == --download ]]; then
        curl -q --proto '=https' --proto-redir '=https' --location --fail \
            --silent --show-error --max-time 240 --output "$tools/download" "$url"
        echo "$hash  $tools/download" | sha256sum --check
        mv -T -- "$tools/download" "$file"
    fi
    [[ -f $file && ! -L $file ]] || { echo "Missing $1. Use --download first." >&2; exit 1; }
    echo "$hash  $file" | sha256sum --check
}
k8s=https://dl.k8s.io/release/v1.37.1/bin/linux/amd64
artifact kube-apiserver de9b1b43c10143f448408b3aaf15f44fd5248b97a56301417a1fe2f1fc47a691 "$k8s/kube-apiserver"
artifact kubectl-1.37 65691ff77eb6fa44c908b77a1082c9f092c3b9733b5cefabec0d1104890e21a8 "$k8s/kubectl"
artifact etcd.tar.gz b05cb07f5686dab8f9cdab89986b44f0dd24aaf5c627176aff325e21fa56f9f0 \
    https://github.com/etcd-io/etcd/releases/download/v3.7.0/etcd-v3.7.0-linux-amd64.tar.gz
artifact flux.tar.gz bb8d4e122bbd22224ecbbd519e0ef65d74e2468410f4293ad56926d1db769544 \
    https://github.com/fluxcd/flux2/releases/download/v2.10.2/flux_2.10.2_linux_amd64.tar.gz
cp "$cache/kube-apiserver" "$cache/kubectl-1.37" "$tools/"
tar -xOzf "$cache/etcd.tar.gz" etcd-v3.7.0-linux-amd64/etcd > "$tools/etcd"
tar -xOzf "$cache/flux.tar.gz" flux > "$tools/flux"
chmod 0500 "$tools"/*
mkdir "$tools/crds"
cp distribution/crds/*/*.yaml "$tools/crds/"
CGO_ENABLED=0 GOPROXY=off GOENV=off GOTOOLCHAIN=local GOWORK=off go test -buildvcs=false \
    -c -tags localapi -o "$tools/check" ./integrations/flux/delivery

# No host network, home, sockets, config, disk state or writable host mount.
# Both fixtures are public synthetic resources shipped with the product.
bwrap --unshare-user --unshare-net --unshare-pid --unshare-ipc --unshare-uts \
    --unshare-cgroup-try --disable-userns --assert-userns-disabled --cap-drop ALL \
    --uid 1000 --gid 1000 --hostname chomage-local-api --new-session --die-with-parent \
    --clearenv --setenv PATH /bin --setenv HOME /tmp --setenv GOMAXPROCS 2 \
    --ro-bind "$tools" /bin \
    --ro-bind tests/fixtures/offline/chomage.yaml /tests/fixtures/offline/chomage.yaml \
    --ro-bind "$tools/crds" /crds \
    --ro-bind applications/dashboard/examples/console.yaml /examples/console.yaml \
    --dev /dev --proc /proc --size 536870912 --tmpfs /tmp --chmod 0700 /tmp \
    --remount-ro / --chdir /tmp /bin/check -test.v -test.run '^TestLocalAPI$' -test.timeout 4m
