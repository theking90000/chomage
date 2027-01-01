#!/usr/bin/env bash
# Disposable Kubernetes API and real upstream binaries, no existing cluster.
set -euo pipefail
umask 077
cd "$(dirname "$0")"
dir=$(mktemp -d)
pids=()
finish() {
  # Stop API consumers before their backing servers.
  for ((i=${#pids[@]}-1;i>=0;i--)); do
    kill "${pids[i]}" 2>/dev/null || true
    wait "${pids[i]}" 2>/dev/null || true
  done
  rm -rf -- "$dir"
}
trap finish EXIT
export KUBECONFIG="$dir/config" SSO_INTEGRATION_DIR="$dir"
# Extract the exact Linux binaries used by the chart.
extract() {
  local id
  id=$(docker create "$1")
  docker cp "$id:$2" "$dir/"
  docker rm "$id" >/dev/null
}
extract "$(awk '/image: ghcr.io\/aclerici38\// {print $2}' chart/upstream/operator-*.yaml)" /manager
extract "$(awk '/image: ghcr.io\/pocket-id\// {print $2}' chart/templates/instance.yaml)" /app/pocket-id
openssl req -x509 -nodes -newkey rsa:2048 -keyout "$dir/client.key" -out "$dir/client.crt" \
  -days 1 -subj '/CN=test/O=system:masters' -addext "subjectAltName=IP:127.0.0.1" 2>"$dir/tls.log"
openssl genrsa -out "$dir/sa.key" 2048 2>/dev/null
kubectl config set-cluster test --server=https://127.0.0.1:16443 --certificate-authority="$dir/client.crt"
kubectl config set-credentials test --client-certificate="$dir/client.crt" --client-key="$dir/client.key"
kubectl config set-context test --cluster=test --user=test
kubectl config use-context test
etcd --data-dir="$dir/db" --listen-client-urls=http://127.0.0.1:22379 \
  --advertise-client-urls=http://127.0.0.1:22379 >"$dir/etcd.log" 2>&1 &
pids+=($!)
kube-apiserver --etcd-servers=http://127.0.0.1:22379 --bind-address=127.0.0.1 \
  --advertise-address=127.0.0.1 --secure-port=16443 --service-cluster-ip-range=10.0.0.0/24 \
  --tls-cert-file="$dir/client.crt" --tls-private-key-file="$dir/client.key" \
  --service-account-signing-key-file="$dir/sa.key" --service-account-key-file="$dir/sa.key" \
  --service-account-issuer=https://example.test --client-ca-file="$dir/client.crt" \
  --authorization-mode=RBAC --disable-admission-plugins=ServiceAccount >"$dir/api.log" 2>&1 &
pids+=($!)
openssl rand -hex 32 | tr -d '\n' >"$dir/api-key"
(
  cd "$dir"
  export HOST=127.0.0.1 PORT=17411 APP_URL=http://localhost:17411 ANALYTICS_DISABLED=true VERSION_CHECK_DISABLED=true
  ENCRYPTION_KEY=$(openssl rand -hex 32) STATIC_API_KEY=$(cat api-key) exec ./pocket-id
) >"$dir/server.log" 2>&1 &
pids+=($!)
for _ in {1..60}; do
  for pid in "${pids[@]}"; do kill -0 "$pid"; done
  if kubectl get --raw=/readyz >/dev/null 2>&1 && curl -fs http://127.0.0.1:17411/.well-known/openid-configuration >/dev/null; then break; fi
  sleep 1
done
kubectl get --raw=/readyz >/dev/null
curl -fs http://127.0.0.1:17411/.well-known/openid-configuration >/dev/null
kubectl create namespace chomage-system
kubectl create namespace apps
kubectl create -f chart/crds
kubectl -n chomage-system create secret generic pid-access --from-file=key="$dir/api-key"
kubectl create -f - <<'YAML'
apiVersion: pocketid.internal/v1alpha1
kind: PocketIDInstance
metadata: {name: pocket-id, namespace: chomage-system}
spec:
  external:
    url: http://localhost:17411
    apiUrl: http://127.0.0.1:17411
    apiKeySecretRef: {name: pid-access, key: key}
YAML
# No scheduler in this API. Use the chart's own RBAC and bootstrap declarations.
helm template sso chart -n chomage-system \
  --set image=sso:test,storageClassName=local,credentialsRef.name=key,ingress.domain=sso.example.com,admin.username=operator,admin.email=ops@example.com \
  -s templates/resources.yaml -s templates/cleanup.yaml -s templates/controller.yaml |
  kubectl create -f -
mkdir -p "$dir/bootstrap/templates"
cp chart/Chart.yaml chart/values.yaml "$dir/bootstrap/"
cp chart/templates/bootstrap.yaml "$dir/bootstrap/templates/"
install_bootstrap() {
  helm install sso "$dir/bootstrap" -n chomage-system --set admin.username=operator,admin.email=ops@example.com
}
install_bootstrap
RESYNC_INTERVAL=3s "$dir/manager" --health-probe-bind-address=127.0.0.1:18081 >"$dir/operator.log" 2>&1 &
pids+=($!)
go test -count=1 -run '^TestPocketIDIntegration$' -v .
# No Job controller here. The test invoked the hook directly with its RBAC.
helm uninstall sso -n chomage-system
# This disposable API has no garbage collector. Remove the old user's
# owned Secrets here only, after the operator has released its finalizer.
for name in bootstrap-admin-login-code bootstrap-admin-user-data; do
  owner=$(kubectl -n chomage-system get secret "$name" -o jsonpath='{.metadata.ownerReferences[0].uid}')
  test "$owner" = "$(cat "$dir/admin-uid")"
  kubectl -n chomage-system delete secret "$name"
done
install_bootstrap
kubectl -n chomage-system wait --for=condition=Ready pocketiduser/bootstrap-admin --timeout=90s
test "$(kubectl -n chomage-system get pocketiduser bootstrap-admin -o jsonpath='{.status.userID}')" = "$(cat "$dir/admin-id")"
echo "Bootstrap account retained across uninstall and reinstall"
