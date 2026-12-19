"""Observe enhanced PCM without changing the audio or gating recognition."""
import logging
import queue
import threading
import time

import numpy as np
import onnxruntime as ort

from audio_guard import AudioGuard

LOG = logging.getLogger(__name__)


class ShadowGuard(AudioGuard):
    def __init__(self, model_dir, threads):
        super().__init__(model_dir, threads)
        if self.enable_tagger or self.gtcrn_sess is None or len(self.labels) != 527:
            raise RuntimeError("Expected GTCRN, 527 labels and legacy tagger off")
        options = ort.SessionOptions()
        options.intra_op_num_threads = options.inter_op_num_threads = 1
        self.ced_sess = ort.InferenceSession(
            str(self.model_dir / "ced_tiny.int8.onnx"), options,
            providers=["CPUExecutionProvider"])
        self.window = np.hanning(513)[:-1]
        freq = np.linspace(0, 8000, 257)[:, None]
        edges = 700 * (10 ** np.linspace(0, np.log10(1 + 8000 / 700), 66) - 1)
        slopes = edges - freq
        self.bank = np.maximum(0, np.minimum(
            -slopes[:, :-2] / np.diff(edges)[:-1],
            slopes[:, 2:] / np.diff(edges)[1:])).astype(np.float32)
        self.jobs = queue.Queue(maxsize=4)
        threading.Thread(target=self._worker, name="ced-shadow", daemon=True).start()
        LOG.info("CED_SHADOW ready threshold=%.2f max_seconds=10", self.min_speech_prob)

    def _extract_ced_feats(self, samples):
        # CED uses centered Hann frames and power Mel in dB (120 dB range).
        frames = np.lib.stride_tricks.sliding_window_view(
            np.pad(samples, 256, mode="reflect"), 512)[::160]
        power = abs(np.fft.rfft(frames * self.window, axis=1)) ** 2
        db = 10 * np.log10(np.maximum(power @ self.bank, 1e-10))
        return np.maximum(db, db.max() - 120).T[None].astype(np.float32)

    def observe(self, pcm, enh_ms, probe=False):
        try:
            self.jobs.put_nowait((pcm, enh_ms, probe, time.time_ns()))
        except queue.Full:
            LOG.warning("CED_SHADOW skipped reason=queue_full")

    def measure(self, pcm):
        samples = np.frombuffer(pcm, dtype="<i2")
        parts = np.array_split(samples, (len(samples) + 159999) // 160000)
        tags = [self.classify(part.tobytes()) for part in parts]
        best = max(tags, key=lambda t: (t["allow"], t["speech_prob"]))
        return best, len(parts), sum(t["ms"] for t in tags)

    def _worker(self):
        while True:
            pcm, enh_ms, probe, stamp = self.jobs.get()
            try:
                tag, parts, elapsed = self.measure(pcm)
                LOG.info("CED_SHADOW probe=%d at_ms=%d would_reject=%d speech=%.3f top=%s "
                         "audio_ms=%d parts=%d gtcrn_ms=%.1f tag_ms=%.1f",
                         probe, stamp // 1000000, not tag["allow"], tag["speech_prob"],
                         tag["top_label"], len(pcm) // 32, parts, enh_ms, elapsed)
            except Exception:
                LOG.exception("CED_SHADOW failed at_ms=%d", stamp // 1000000)
            finally:
                self.jobs.task_done()
                del pcm
