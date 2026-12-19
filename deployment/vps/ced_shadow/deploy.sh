#!/bin/bash
set -euo pipefail
src=$(cd "$(dirname "$0")" && pwd)
hostname -I | tr ' ' '\n' | grep -Fx '180.93.42.96'
cd /opt/docker/antigravity/xiaozhi-go
c=xiaozhi-go-asr-chunkformer-1
d=$(python3 -c 'import json; print(json.load(open("runtime/chunkformer-current.json"))["release"])')
g=runtime/audio-guard
file=$g/chunkformer_bridge.py
compose() {
  docker compose --env-file "$d/release.env" -f compose.yaml -f "$d/compose.chunkformer.yaml" "$@"
}
start() {
  compose up -d --force-recreate --no-deps --no-build --pull never --wait --wait-timeout 120 asr-chunkformer
}
envhash() {
  docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$c" | sort | sha256sum
}
sha256sum -c <<HASHES
398647bf817f7a84b5dbf493ac16c64f9b342784c7c5fd47d2a1c3fe75a63e58  $d/compose.chunkformer.yaml
2f3cc25d80564ebd3e25340091fc3719f91e7d2f6dfb35531488923715b9b8b5  $g/audio_guard.py
0a1ef62eba30f3448143146d4e3e404a680a9d7b6936d81a951ac6b8f5690bb6  $file
73aa22e783115f6a4ae169b36089907e07d0fd44795595eddea9c1bfc74cc945  $g/ced_tiny.int8.onnx
cdd1049833c4b86127c2773ac0d14a2754b6a6d0d1798002ed5c66e699708429  $g/class_labels_indices.csv
HASHES
test ! -e "$g/ced_shadow.py"
live=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.config-hash"}}' "$c")
test "$(compose config --hash asr-chunkformer)" = "asr-chunkformer $live"
before=$(envhash)
image=$(docker inspect -f '{{.Image}}' "$c")
tar -C "$src" -cf - prepare.py ced_shadow.py test_shadow.py | bash "$src/preflight.sh"
python3 "$src/prepare.py" "$file" "$src/candidate.py"
backup=$(mktemp -d runtime/before-ced-shadow.XXXXXX)
cp -p "$file" "$backup/"
echo "Backup $backup"
rollback() {
  cp -p "$backup/chunkformer_bridge.py" "$file"
  rm -f "$g/ced_shadow.py"
  start
}
trap rollback EXIT
install -m 644 "$src/ced_shadow.py" "$g/ced_shadow.py"
install -m 644 "$src/candidate.py" "$file"
start
test "$before" = "$(envhash)"
test "$image" = "$(docker inspect -f '{{.Image}}' "$c")"
docker exec "$c" python -c 'import json, urllib.request; assert json.load(urllib.request.urlopen("http://127.0.0.1:10096/health",timeout=5))["ready"]'
logs=$(docker logs --tail 300 "$c" 2>&1)
grep -F 'CED_SHADOW ready threshold=0.12' <<<"$logs"
grep -F 'CED_SHADOW probe=1' <<<"$logs"
trap - EXIT
