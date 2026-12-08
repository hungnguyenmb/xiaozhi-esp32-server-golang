"""ChunkFormer ONNX INT8 CPU qua giao thức FunASR offline, chỉ trong mạng Docker."""

import asyncio
import json
import logging
import os
import time
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from pathlib import Path

import numpy as np
from aiohttp import WSMsgType, web

LOG = logging.getLogger(__name__)
SAMPLE_RATE = 16000
MAX_AUDIO_BYTES = SAMPLE_RATE * 2 * 60


class BusyError(Exception):
    pass


@dataclass
class Job:
    pcm: bytes
    future: asyncio.Future
    submitted: float
    deadline: float


class InferenceQueue:
    """Một native inference tại một thời điểm; timeout không giải phóng worker sớm."""

    def __init__(self, recognize, capacity=4, timeout=30):
        self.recognize = recognize
        self.queue = asyncio.Queue(maxsize=capacity)
        self.timeout = timeout
        self.executor = ThreadPoolExecutor(max_workers=1)
        self.task = None
        self.running = False

    def start(self):
        self.task = asyncio.create_task(self.work())

    def submit(self, pcm):
        loop = asyncio.get_running_loop()
        job = Job(pcm, loop.create_future(), time.monotonic(), 0)
        job.deadline = job.submitted + self.timeout
        try:
            self.queue.put_nowait(job)
        except asyncio.QueueFull as exc:
            raise BusyError from exc
        return job.future

    async def work(self):
        while True:
            job = await self.queue.get()
            try:
                if job.future.cancelled():
                    continue
                started = time.monotonic()
                if started >= job.deadline:
                    job.future.set_exception(TimeoutError())
                    continue
                self.running = True
                try:
                    text = await asyncio.get_running_loop().run_in_executor(
                        self.executor, self.recognize, job.pcm
                    )
                    elapsed = time.monotonic() - started
                    metrics = {
                        "queue_ms": round((started - job.submitted) * 1000, 2),
                        "inference_ms": round(elapsed * 1000, 2),
                        "audio_s": len(job.pcm) / 32000,
                    }
                    LOG.info("ASR %s", json.dumps(metrics))
                    if not job.future.done():
                        job.future.set_result((text, metrics))
                except Exception:
                    LOG.exception("ASR inference failed")
                    if not job.future.done():
                        job.future.set_exception(RuntimeError("ASR inference failed"))
                finally:
                    self.running = False
            finally:
                self.queue.task_done()

    async def close(self):
        while not self.queue.empty():
            job = self.queue.get_nowait()
            job.future.cancel()
            self.queue.task_done()
        await self.queue.join()
        self.task.cancel()
        await asyncio.gather(self.task, return_exceptions=True)
        self.executor.shutdown(wait=True)


def extract_fbank(pcm, *, sample_rate=16000, num_mel_bins=80, frame_length=25, frame_shift=10):
    """PCM16 mono bytes -> Kaldi fbank (T, num_mel_bins) float32 matching ChunkFormer."""
    import kaldi_native_fbank as knf

    samples = np.frombuffer(pcm, dtype="<i2").astype(np.float32)
    opts = knf.FbankOptions()
    opts.frame_opts.dither = 0.0
    opts.frame_opts.snip_edges = True
    opts.frame_opts.samp_freq = float(sample_rate)
    opts.frame_opts.frame_length_ms = float(frame_length)
    opts.frame_opts.frame_shift_ms = float(frame_shift)
    opts.mel_opts.num_bins = int(num_mel_bins)
    opts.energy_floor = 0.0

    fbank = knf.OnlineFbank(opts)
    fbank.accept_waveform(float(sample_rate), samples)
    fbank.input_finished()
    num_frames = fbank.num_frames_ready
    if num_frames <= 0:
        return np.zeros((0, num_mel_bins), dtype=np.float32)
    return np.stack([fbank.get_frame(i) for i in range(num_frames)], axis=0).astype(np.float32, copy=False)


def ctc_collapse(token_ids, blank_id=0):
    """CTC greedy collapse: merge consecutive duplicates then drop blank_id."""
    out = []
    prev = -1
    for tok in token_ids:
        if tok != prev:
            if tok != blank_id:
                out.append(tok)
            prev = tok
    return out


def load_vocab(path):
    vocab = {}
    with Path(path).open("r", encoding="utf-8") as stream:
        for line in stream:
            parts = line.strip().split()
            if len(parts) == 2:
                vocab[int(parts[1])] = parts[0]
    if not vocab:
        raise ValueError("Empty vocab.txt")
    return vocab


def load_recognizer(model_dir, threads):
    import onnxruntime as ort
    from prepare_chunkformer import verify_model

    model_dir = Path(model_dir)
    manifest = verify_model(model_dir)
    meta = json.loads((model_dir / "onnx_config.json").read_text(encoding="utf-8"))
    vocab = load_vocab(model_dir / "vocab.txt")
    blank_id = int(meta.get("blank_id", 0))
    subsampling = int(meta.get("subsampling_rate", 8))
    min_frames = max(16, subsampling * 2)
    feat = meta.get("feature", {})
    sample_rate = int(feat.get("sample_rate", SAMPLE_RATE))
    num_mel_bins = int(feat.get("num_mel_bins", meta.get("feat_dim", 80)))
    frame_length = int(feat.get("frame_length", 25))
    frame_shift = int(feat.get("frame_shift", 10))

    sess_opts = ort.SessionOptions()
    sess_opts.intra_op_num_threads = int(threads)
    sess_opts.inter_op_num_threads = 1
    sess_opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL

    encoder = ort.InferenceSession(
        str(model_dir / "encoder_full.int8.onnx"),
        sess_options=sess_opts,
        providers=["CPUExecutionProvider"],
    )
    ctc = ort.InferenceSession(
        str(model_dir / "ctc.int8.onnx"),
        sess_options=sess_opts,
        providers=["CPUExecutionProvider"],
    )

    def recognize(pcm):
        if not pcm:
            return ""
        samples = np.frombuffer(pcm, dtype="<i2")
        if not np.any(samples):
            return ""
        feats = extract_fbank(
            pcm,
            sample_rate=sample_rate,
            num_mel_bins=num_mel_bins,
            frame_length=frame_length,
            frame_shift=frame_shift,
        )
        if feats.shape[0] == 0:
            return ""
        if feats.shape[0] < min_frames:
            feats = np.pad(feats, ((0, min_frames - feats.shape[0]), (0, 0)))
        feats_batch = feats[None, :, :]
        feat_lens = np.array([feats.shape[0]], dtype=np.int64)
        enc_out, enc_lens = encoder.run(
            ["enc_out", "enc_lens"],
            {"feats": feats_batch, "feat_lens": feat_lens},
        )
        enc_len = int(enc_lens[0])
        if enc_len <= 0:
            return ""
        (log_probs,) = ctc.run(["log_probs"], {"enc_out": enc_out})
        hyp = np.asarray(log_probs)[0, :enc_len].argmax(axis=-1).tolist()
        tokens = ctc_collapse(hyp, blank_id=blank_id)
        return "".join(vocab.get(t, "") for t in tokens).replace("\u2581", " ").strip()

    # Nonzero input exercises fbank + encoder + CTC rather than the zero-audio bypass.
    recognize((np.ones(SAMPLE_RATE, dtype="<i2") * 2).tobytes())
    return recognize, manifest


def make_app(recognize=None, *, capacity=4, timeout=30, max_connections=16,
             max_audio_bytes=MAX_AUDIO_BYTES):
    connections = set()
    connection_lock = asyncio.Lock()
    state = {"ready": False, "model": None}
    app = web.Application()

    async def on_startup(application):
        if recognize is None:
            model_dir = Path(os.environ.get("MODEL_DIR", "/models"))
            threads = int(os.environ.get("CHUNKFORMER_THREADS", "2"))
            loaded, manifest = await asyncio.get_running_loop().run_in_executor(
                None, load_recognizer, model_dir, threads
            )
            state["model"] = {
                "source": manifest["source"],
                "revision": manifest["revision"],
                "quantization": manifest["quantization"],
            }
            worker = InferenceQueue(loaded, capacity=capacity, timeout=timeout)
        else:
            state["model"] = {"source": "injected"}
            worker = InferenceQueue(recognize, capacity=capacity, timeout=timeout)
        worker.start()
        application["queue"] = worker
        state["ready"] = True

    async def on_cleanup(application):
        state["ready"] = False
        for ws in list(connections):
            await ws.close(code=1001, message=b"Server shutting down")
        if "queue" in application:
            await application["queue"].close()

    async def health(request):
        if not state["ready"]:
            return web.json_response({"ready": False}, status=503)
        queue = request.app["queue"]
        return web.json_response({
            "ready": True,
            "model": state["model"],
            "queued": queue.queue.qsize(),
            "running": queue.running,
            "connections": len(connections),
        })

    async def handle(request):
        if not state["ready"]:
            raise web.HTTPServiceUnavailable(text="ASR warming up")
        async with connection_lock:
            if len(connections) >= max_connections:
                raise web.HTTPServiceUnavailable(text="ASR connection limit")
            ws = web.WebSocketResponse(max_msg_size=1024 * 1024, receive_timeout=90)
            connections.add(ws)
        try:
            await ws.prepare(request)
            pcm = bytearray()
            speaking = False
            wav_name = "stream"
            async for msg in ws:
                if msg.type == WSMsgType.BINARY:
                    if not speaking:
                        await ws.close(code=1008, message=b"Audio before is_speaking=true")
                        break
                    if len(pcm) + len(msg.data) > max_audio_bytes:
                        await ws.close(code=1009, message=b"Maximum audio exceeded")
                        break
                    pcm.extend(msg.data)
                elif msg.type == WSMsgType.TEXT:
                    try:
                        control = json.loads(msg.data)
                    except ValueError:
                        await ws.close(code=1007, message=b"Invalid JSON")
                        break
                    if not isinstance(control, dict) or not isinstance(control.get("is_speaking"), bool):
                        await ws.close(code=1007, message=b"Expected object with boolean is_speaking")
                        break
                    if "wav_name" in control:
                        if not isinstance(control["wav_name"], str):
                            await ws.close(code=1007, message=b"Expected string wav_name")
                            break
                        wav_name = control["wav_name"]
                    if control.get("audio_fs", SAMPLE_RATE) != SAMPLE_RATE:
                        await ws.close(code=1003, message=b"Expected 16000Hz PCM16")
                        break
                    if control.get("wav_format", "pcm") != "pcm":
                        await ws.close(code=1003, message=b"Expected pcm wav_format")
                        break
                    if control.get("mode", "offline") != "offline":
                        await ws.close(code=1003, message=b"Expected offline mode")
                        break
                    if control["is_speaking"]:
                        pcm.clear()
                        speaking = True
                    else:
                        if not speaking:
                            await ws.close(code=1008, message=b"is_speaking=false without start")
                            break
                        speaking = False
                        if len(pcm) % 2:
                            await ws.close(code=1007, message=b"Invalid PCM16 length")
                            break
                        raw = bytes(pcm)
                        pcm.clear()
                        if not raw:
                            await ws.send_json({
                                "text": "",
                                "is_final": True,
                                "mode": "offline",
                                "wav_name": wav_name,
                                "metrics": {"queue_ms": 0.0, "inference_ms": 0.0, "audio_s": 0.0},
                            })
                            continue
                        try:
                            future = request.app["queue"].submit(raw)
                        except BusyError:
                            await ws.close(code=1013, message=b"ASR busy")
                            break
                        try:
                            text, metrics = await asyncio.wait_for(future, timeout=timeout)
                        except TimeoutError:
                            future.cancel()
                            await ws.close(code=1013, message=b"ASR timeout")
                            break
                        except RuntimeError:
                            await ws.close(code=1011, message=b"ASR inference error")
                            break
                        await ws.send_json({
                            "text": text,
                            "is_final": True,
                            "mode": "offline",
                            "wav_name": wav_name,
                            "metrics": metrics,
                        })
                elif msg.type == WSMsgType.ERROR:
                    break
        finally:
            connections.discard(ws)
        return ws

    app.on_startup.append(on_startup)
    app.on_cleanup.append(on_cleanup)
    app.router.add_get("/health", health)
    app.router.add_get("/", handle)
    return app


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    web.run_app(make_app(), host="0.0.0.0", port=10096)
