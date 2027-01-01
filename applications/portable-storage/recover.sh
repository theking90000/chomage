#!/usr/bin/env bash
# Print a recovery manifest. Creation requires a storage administrator.
set -euo pipefail
if [[ $# != 3 || ! $3 =~ ^[0-9a-f]{64}$ ]]; then
  echo "Usage: $0 namespace new-pending-pvc full-restic-snapshot-id" >&2
  exit 2
fi
claim=$(kubectl -n "$1" get pvc "$2" -o json)
class=$(jq -er 'select(.status.phase == "Pending" and (.spec.volumeName == null)
  and .metadata.deletionTimestamp == null and .metadata.uid != null
  and .spec.accessModes == ["ReadWriteOnce"] and (.spec.volumeMode // "Filesystem") == "Filesystem"
  and .spec.dataSource == null and .spec.dataSourceRef == null
  and .metadata.annotations["volume.kubernetes.io/selected-node"] == null)
  | .spec.storageClassName | select(length > 0)' <<<"$claim")
pc=$(kubectl get portablestorageclass "$class" -o json)
uid=$(jq -er 'select(.metadata.deletionTimestamp == null and .status.ready == true) | .metadata.uid' <<<"$pc")
policy=$(jq -ec .spec <<<"$pc")
kubectl get storageclass "$class" -o json | jq -e --arg uid "$uid" --arg class "$class" '
  .metadata.deletionTimestamp == null and .provisioner == "portable.storage.chomage.dev"
  and .parameters.class == $class and .volumeBindingMode == "WaitForFirstConsumer"
  and .reclaimPolicy == "Retain" and any(.metadata.ownerReferences[]; .controller and .uid == $uid)' >/dev/null
repo=$(kubectl get backuprepository "$(jq -er .backup.repository <<<"$policy")" -o json)
pin=$(restic cat config | jq -er '.id|select(test("^[0-9a-f]{64}$"))')
jq -e --arg pin "$pin" '.metadata.generation as $gen | .metadata.deletionTimestamp == null
  and .status.repositoryID == $pin and any(.status.conditions[];
  .type=="Ready" and .status=="True" and .observedGeneration==$gen)' <<<"$repo" >/dev/null
snapshot=$(restic cat snapshot "$3")
contract=$(jq -er '[.tags[]|select(startswith("contract="))|ltrimstr("contract=")] | select(length==1) | .[0]' <<<"$snapshot" |
  python3 -c 'import sys,base64; print(base64.urlsafe_b64decode(sys.stdin.read().strip()+"===").decode())')
# Compare the API-canonical Kubernetes quantity with exact byte counts.
python3 - "$(jq -er .spec.resources.requests.storage <<<"$claim")" "$contract" <<'PY'
import decimal, json, re, sys
m = re.fullmatch(r'([0-9]+(?:\.[0-9]+)?)([KMGTPE]i|[numkMGTPE]|[eE][+-]?[0-9]+)?', sys.argv[1])
if not m:
    sys.exit("Invalid storage quantity")
number, suffix = m.groups()
scale = {"n":-9,"u":-6,"m":-3,"k":3,"M":6,"G":9,"T":12,"P":15,"E":18,"":0}
suffix = suffix or ""
if suffix.endswith("i"):
    factor = 1024 ** ("KMGTPE".index(suffix[0])+1)
else:
    factor = decimal.Decimal(10) ** (scale[suffix] if suffix in scale else int(suffix[1:]))
size = (decimal.Decimal(number)*factor).to_integral_value(rounding=decimal.ROUND_CEILING)
if size <= 0 or size != json.loads(sys.argv[2])["bytes"]:
    sys.exit("PVC and snapshot capacities differ")
PY
jq -en --argjson pvc "$claim" --argjson source "$contract" --argjson policy "$policy" \
  --arg pin "$pin" --arg snapshot "$3" '
  select($source.repositoryID == $pin and $source.bytes > 0) |
  {apiVersion:"storage.chomage.dev/v1",kind:"PortableVolume",
   metadata:{name:("pvc-"+$pvc.metadata.uid),finalizers:["portable.storage.chomage.dev/retain"]},
   spec:{class:$pvc.spec.storageClassName,namespace:$pvc.metadata.namespace,
         claim:$pvc.metadata.name,uid:$pvc.metadata.uid,bytes:$source.bytes,
         policy:($policy|del(.reclaimPolicy)),repositoryID:$pin},
   status:{phase:"Detached",placement:{generation:0},lastBackup:$snapshot}}'
