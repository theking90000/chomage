#!/usr/bin/env bash
# Print a recovery manifest. Creation requires a storage administrator.
set -euo pipefail
if [[ $# != 3 || ! $3 =~ ^[0-9a-f]{64}$ ]]; then
  echo "Usage: $0 namespace new-pending-pvc full-restic-snapshot-id" >&2
  exit 2
fi
claim=$(kubectl -n "$1" get pvc "$2" -o json)
class=$(jq -er 'select(.status.phase == "Pending" and (.spec.volumeName == null) and (.metadata.deletionTimestamp == null)) | .spec.storageClassName' <<<"$claim")
policy=$(kubectl get portablestorageclass "$class" -o json | jq -ec .spec)
repo=$(kubectl get backuprepository "$(jq -r .backup.repository <<<"$policy")" -o json)
pin=$(restic cat config | jq -er .id)
jq -e --arg pin "$pin" '.status.repositoryID == $pin' <<<"$repo" >/dev/null
snapshot=$(restic cat snapshot "$3")
# Decode the immutable source contract from the encrypted snapshot. Never
# copy its claim identity, placement, writers or pool reservations.
contract=$(jq -er '.tags[] | select(startswith("contract=")) | ltrimstr("contract=")' <<<"$snapshot" |
  python3 -c 'import sys,base64; print(base64.urlsafe_b64decode(sys.stdin.read().strip()+"===").decode())')
jq -en --argjson pvc "$claim" --argjson source "$contract" --argjson policy "$policy" \
  --arg pin "$pin" --arg snapshot "$3" '
  select($source.repositoryID == $pin and $source.bytes > 0) |
  {apiVersion:"storage.chomage.dev/v1",kind:"PortableVolume",
   metadata:{name:("pvc-"+$pvc.metadata.uid),finalizers:["portable.storage.chomage.dev/retain"]},
   spec:{class:$pvc.spec.storageClassName,namespace:$pvc.metadata.namespace,
         claim:$pvc.metadata.name,uid:$pvc.metadata.uid,bytes:$source.bytes,
         policy:($policy|del(.reclaimPolicy)),repositoryID:$pin},
   status:{phase:"Detached",placement:{generation:0},lastBackup:$snapshot}}'
