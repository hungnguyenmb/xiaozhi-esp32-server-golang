#!/bin/bash
set -euo pipefail
cd /opt/docker/antigravity/xiaozhi-go
docker run --rm -i --read-only --network none --memory 1g --cpus 1 \
  --tmpfs /tmp:rw,size=8m,mode=1777 -v "$PWD/runtime/audio-guard:/audio-guard:ro" \
  -e OPENBLAS_NUM_THREADS=1 -e AUDIO_GUARD_TAGGER=0 -e AUDIO_GUARD_GTCRN=1 \
  -e AUDIO_GUARD_MIN_SPEECH_PROB=0.12 -e AUDIO_GUARD_GTCRN_WET=0.75 \
  -e PYTHONPATH=/audio-guard --entrypoint sh \
  "$(docker inspect -f '{{.Image}}' xiaozhi-go-asr-chunkformer-1)" \
  -ec 'cd /tmp; tar xf -; python -B prepare.py /audio-guard/chunkformer_bridge.py candidate.py; python -B test_shadow.py'
