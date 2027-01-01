#!/usr/bin/env bash
# Run only against a disposable cluster. Retained volumes and snapshots remain.
set -euo pipefail
if [[ $# != 3 || $2 == "$3" ]]; then
  echo "Usage: $0 class node-a node-b" >&2
  exit 2
fi
ns="portable-test-$(date +%s)"
echo "Creating test resources in $ns"
kubectl create namespace "$ns"
k() { kubectl -n "$ns" "$@"; }
k create -f - <<YAML
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data}
spec:
  storageClassName: $1
  accessModes: [ReadWriteOnce]
  resources: {requests: {storage: 1Gi}}
YAML
pod() {
  local host
  host=$(kubectl get node "$2" -o jsonpath='{.metadata.labels.kubernetes\.io/hostname}')
  k create -f - <<YAML
apiVersion: v1
kind: Pod
metadata: {name: $1}
spec:
  nodeSelector:
    kubernetes.io/hostname: "$host"
  containers:
    - name: test
      image: busybox:1.37
      command: [sleep, "3600"]
      volumeMounts: [{name: data, mountPath: /data}]
  volumes:
    - name: data
      persistentVolumeClaim: {claimName: data}
YAML
  test "$(k get pod "$1" -o jsonpath='{.spec.schedulerName}')" = portable
}
pod first "$2"
pod second "$2"
k wait --for=condition=Ready pod/first pod/second --timeout=10m
pv=$(k get pvc data -o jsonpath='{.spec.volumeName}')
k exec first -- sh -ec 'echo "$1" > /data/sentinel; sync' sh "$ns"
test "$(k exec second -- cat /data/sentinel)" = "$ns"
pod next "$3"
k wait --for=jsonpath='{.status.conditions[?(@.type=="PodScheduled")].status}'=False pod/next --timeout=2m
test -z "$(k get pod next -o jsonpath='{.spec.nodeName}')"
k delete pod first second
k wait --for=condition=Ready pod/next --timeout=30m
test "$(k get pvc data -o jsonpath='{.spec.volumeName}')" = "$pv"
test "$(k exec next -- cat /data/sentinel)" = "$ns"
kubectl get portablevolume "$pv" -o json | jq -e --arg node "$3" \
  '.status.placement.node == $node and .status.placement.generation >= 2 and (.status.lastBackup|length) == 64'
k delete pod next
kubectl wait --for=jsonpath='{.status.phase}'=Detached "portablevolume/$pv" --timeout=30m
echo "Verified $pv. Inspect the retained claim and backups before retiring $ns."
