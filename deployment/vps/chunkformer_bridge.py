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
    """Hỗ trợ 1 hoặc nhiều native inference workers song song; timeout không giải phóng worker sớm."""

    def __init__(self, recognize, capacity=12, timeout=30, workers=1):
        self.recognize = recognize
        self.queue = asyncio.Queue(maxsize=capacity)
        self.timeout = timeout
        self.workers = max(1, int(workers))
        self.executor = ThreadPoolExecutor(max_workers=self.workers)
        self.tasks = []
        self.running_count = 0

    @property
    def running(self):
        return self.running_count > 0

    def start(self):
        self.tasks = [asyncio.create_task(self.work()) for _ in range(self.workers)]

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
                self.running_count += 1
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
                    self.running_count -= 1
            finally:
                self.queue.task_done()

    async def close(self):
        while not self.queue.empty():
            job = self.queue.get_nowait()
            job.future.cancel()
            self.queue.task_done()
        await self.queue.join()
        for task in self.tasks:
            task.cancel()
        await asyncio.gather(*self.tasks, return_exceptions=True)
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


def build_pyctcdecode_labels(vocab, blank_id=0):
    """Convert {id: token} vocab to dense label list for pyctcdecode BPE mode."""
    size = max(vocab) + 1
    labels = []
    for idx in range(size):
        tok = vocab.get(idx, "")
        if idx == blank_id or tok == "<blank>":
            labels.append("")
        elif tok == "<unk>":
            labels.append("\u2047")
        elif tok == "<sos/eos>":
            labels.append("\u2048")
        else:
            labels.append(tok)
    return labels


def load_hotwords(path):
    if not path:
        return []
    p = Path(path)
    if not p.is_file():
        return []
    words = []
    for line in p.read_text(encoding="utf-8").splitlines():
        item = line.strip()
        if item and not item.startswith("#"):
            words.append(item)
    return words


def load_recognizer(model_dir, threads):
    import onnxruntime as ort
    from prepare_chunkformer import verify_model

    model_dir = Path(model_dir)
    manifest = verify_model(model_dir)
    meta = json.loads((model_dir / "onnx_config.json").read_text(encoding="utf-8"))
    vocab = load_vocab(model_dir / "vocab.txt")
    blank_id = int(meta.get("blank_id", 0))
    stream = meta["stream"]
    chunk_size = int(stream["chunk_size"])
    left_context = int(stream["left_context_size"])
    win_size = int(stream["size"])
    stride = int(stream["stride"])
    num_blocks = int(meta["num_blocks"])
    heads = int(meta["attention_heads"])
    d_out = int(meta["encoder_output_size"])
    conv_lorder = int(meta["cnn_lorder"])
    subsampling = int(meta.get("subsampling_rate", 8))
    feat = meta.get("feature", {})
    sample_rate = int(feat.get("sample_rate", SAMPLE_RATE))
    num_mel_bins = int(feat.get("num_mel_bins", meta.get("feat_dim", 80)))
    frame_length = int(feat.get("frame_length", 25))
    frame_shift = int(feat.get("frame_shift", 10))

    decoder_mode = os.environ.get("CHUNKFORMER_DECODER", "beam").strip().lower()
    beam_width = int(os.environ.get("CHUNKFORMER_BEAM_WIDTH", "16"))
    hotword_weight = float(os.environ.get("CHUNKFORMER_HOTWORD_WEIGHT", "3.0"))
    hotwords = load_hotwords(os.environ.get("CHUNKFORMER_HOTWORDS_PATH", ""))
    lm_path_env = os.environ.get("CHUNKFORMER_LM_PATH", "").strip()
    lm_path = lm_path_env if lm_path_env and Path(lm_path_env).is_file() else None

    beam_decoder = None
    if decoder_mode == "beam":
        from pyctcdecode import build_ctcdecoder

        labels = build_pyctcdecode_labels(vocab, blank_id=blank_id)
        unigrams = [tok.lstrip("\u2581") for tok in vocab.values() if tok.startswith("\u2581") and len(tok) > 1]
        beam_decoder = build_ctcdecoder(
            labels=labels,
            kenlm_model_path=lm_path,
            unigrams=unigrams,
            alpha=float(os.environ.get("CHUNKFORMER_LM_ALPHA", "0.5")),
            beta=float(os.environ.get("CHUNKFORMER_LM_BETA", "1.0")),
        )

    sess_opts = ort.SessionOptions()
    sess_opts.intra_op_num_threads = int(threads)
    sess_opts.inter_op_num_threads = 1
    sess_opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL

    encoder = ort.InferenceSession(
        str(model_dir / "encoder_chunk.int8.onnx"),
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
        x = feats[None, :, :].astype(np.float32, copy=False)
        t = x.shape[1]
        if t >= win_size:
            pad = (stride - ((t - win_size) % stride)) % stride
        else:
            pad = win_size - t
        if pad > 0:
            x = np.pad(x, ((0, 0), (0, pad), (0, 0)))

        att_cache = np.zeros((num_blocks, 1, heads, left_context, d_out // heads * 2), dtype=np.float32)
        cnn_cache = np.zeros((num_blocks, 1, d_out, conv_lorder), dtype=np.float32)
        outs = []
        offset = 0
        total = x.shape[1]
        for i in range(0, total - win_size + stride, stride):
            chunk = x[:, i : i + win_size, :]
            enc_out, att_cache, cnn_cache = encoder.run(
                ["enc_out", "r_att_cache", "r_cnn_cache"],
                {
                    "chunk": chunk,
                    "att_cache": att_cache,
                    "cnn_cache": cnn_cache,
                    "offset": np.array(offset, dtype=np.int64),
                },
            )
            if i + win_size < total:
                enc_out = enc_out[:, :chunk_size, :]
            outs.append(enc_out)
            offset += chunk_size
        full_enc = np.concatenate(outs, axis=1)
        (log_probs,) = ctc.run(["log_probs"], {"enc_out": full_enc})
        n_valid = max(1, (t + subsampling - 1) // subsampling)
        logits = np.asarray(log_probs)[0, :n_valid]
        if beam_decoder is not None:
            text = beam_decoder.decode(
                logits,
                beam_width=beam_width,
                hotwords=hotwords or None,
                hotword_weight=hotword_weight,
            )
            return text.replace("\u2047", "").replace("\u2048", "").strip()
        hyp = logits.argmax(axis=-1).tolist()
        tokens = ctc_collapse(hyp, blank_id=blank_id)
        return "".join(vocab.get(t, "") for t in tokens).replace("\u2581", " ").strip()

    # Nonzero input exercises fbank + encoder + CTC + decoder rather than zero-audio bypass.
    recognize((np.ones(SAMPLE_RATE, dtype="<i2") * 2).tobytes())
    runtime_info = {
        **manifest,
        "decoder": "beam" if beam_decoder is not None else "greedy",
        "beam_width": beam_width if beam_decoder is not None else 1,
        "hotwords_count": len(hotwords),
        "lm_loaded": lm_path is not None,
    }
    return recognize, runtime_info


def make_app(recognize=None, *, capacity=None, timeout=30, max_connections=None,
             max_audio_bytes=MAX_AUDIO_BYTES, keepwarm_interval_s=None, workers=None):
    connections = set()
    connection_lock = asyncio.Lock()
    state = {"ready": False, "model": None}
    if capacity is None:
        capacity = int(os.environ.get("CHUNKFORMER_QUEUE_CAPACITY", "12"))
    if max_connections is None:
        max_connections = int(os.environ.get("CHUNKFORMER_MAX_CONNECTIONS", "32"))
    if workers is None:
        workers = int(os.environ.get("CHUNKFORMER_WORKERS", "1"))
    if keepwarm_interval_s is None:
        keepwarm_interval_s = int(os.environ.get("CHUNKFORMER_KEEPWARM_INTERVAL_S", "600"))
    app = web.Application()

    async def keep_warm_loop(worker):
        pulse = (np.ones(SAMPLE_RATE // 2, dtype="<i2") * 2).tobytes()
        while True:
            await asyncio.sleep(keepwarm_interval_s)
            if not state["ready"] or worker.running or not worker.queue.empty():
                continue
            try:
                fut = worker.submit(pulse)
                await asyncio.wait_for(fut, timeout=timeout)
                LOG.info("ASR keep-warm pulse completed")
            except (BusyError, TimeoutError, RuntimeError):
                pass

    async def on_startup(application):
        if recognize is None:
            model_dir = Path(os.environ.get("MODEL_DIR", "/models"))
            threads = int(os.environ.get("CHUNKFORMER_THREADS", "2"))
            loaded, info = await asyncio.get_running_loop().run_in_executor(
                None, load_recognizer, model_dir, threads
            )
            state["model"] = {
                "source": info["source"],
                "revision": info["revision"],
                "quantization": info["quantization"],
                "chunk_config": info["chunk_config"],
                "decoder": info["decoder"],
                "beam_width": info["beam_width"],
                "hotwords_count": info["hotwords_count"],
                "lm_loaded": info["lm_loaded"],
                "workers": workers,
                "queue_capacity": capacity,
                "keepwarm_interval_s": keepwarm_interval_s,
            }
            worker = InferenceQueue(loaded, capacity=capacity, timeout=timeout, workers=workers)
        else:
            state["model"] = {
                "source": "injected",
                "workers": workers,
                "queue_capacity": capacity,
                "keepwarm_interval_s": keepwarm_interval_s,
            }
            worker = InferenceQueue(recognize, capacity=capacity, timeout=timeout, workers=workers)
        worker.start()
        application["queue"] = worker
        if keepwarm_interval_s > 0:
            application["keepwarm_task"] = asyncio.create_task(keep_warm_loop(worker))
        state["ready"] = True

    async def on_cleanup(application):
        state["ready"] = False
        keepwarm = application.get("keepwarm_task")
        if keepwarm is not None:
            keepwarm.cancel()
            await asyncio.gather(keepwarm, return_exceptions=True)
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
