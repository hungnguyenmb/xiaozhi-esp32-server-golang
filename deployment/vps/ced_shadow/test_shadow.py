import logging
import queue
import numpy as np
from ced_shadow import ShadowGuard

guard = ShadowGuard("/audio-guard", 1)
assert guard.min_speech_prob == 0.12 and guard.gtcrn_wet == 0.75
silence = bytes(32000)
tag, parts, _ = guard.measure(silence)
assert not tag["allow"] and parts == 1
assert guard.measure(bytes(60 * 32000))[1] == 6
assert guard._extract_ced_feats(np.zeros(16000)).shape == (1, 64, 101)
guard.classify = lambda pcm: {"allow": any(pcm), "speech_prob": float(any(pcm)), "ms": 1}
assert guard.measure(bytes(320000) + b"\1\0")[0]["allow"]
logging.disable(logging.CRITICAL)
guard.classify = lambda pcm: 1 / 0
guard.observe(silence, 0)
guard.jobs.join()
assert guard.jobs.unfinished_tasks == 0
guard.jobs = queue.Queue(1)
guard.jobs.put(None)
guard.observe(silence, 0)
print("PASS shadow reject, long clips, any-pass, error and saturation")
