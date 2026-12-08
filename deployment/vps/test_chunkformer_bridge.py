"""Contract, CTC decode, manifest và rollout tests cho ChunkFormer (không cần model weights)."""

import asyncio
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from aiohttp import WSMsgType, WSServerHandshakeError
from aiohttp.test_utils import TestClient, TestServer

from chunkformer_bridge import (
    build_pyctcdecode_labels,
    ctc_collapse,
    load_hotwords,
    load_vocab,
    make_app,
)
from configure_chunkformer import CONFIG_ID, SETTINGS, configure
from prepare_chunkformer import checksums, verify_model


class ChunkFormerUnitTests(unittest.TestCase):
    def test_ctc_collapse_merges_repeats_and_drops_blank(self):
        self.assertEqual(ctc_collapse([0, 1, 1, 0, 2, 2, 2, 1, 0], blank_id=0), [1, 2, 1])
        self.assertEqual(ctc_collapse([0, 0, 0], blank_id=0), [])

    def test_build_pyctcdecode_labels_and_hotwords(self):
        vocab = {0: "<blank>", 1: "<unk>", 2: "\u2581tam", 3: "\u2581quốc", 4: "<sos/eos>"}
        self.assertEqual(
            build_pyctcdecode_labels(vocab, blank_id=0),
            ["", "\u2047", "\u2581tam", "\u2581quốc", "\u2048"],
        )
        with tempfile.TemporaryDirectory() as tmp:
            hw = Path(tmp) / "hotwords.txt"
            hw.write_text("# comment\n\nTam Quốc\n  Gia Cát Lượng  \n", encoding="utf-8")
            self.assertEqual(load_hotwords(hw), ["Tam Quốc", "Gia Cát Lượng"])
            self.assertEqual(load_hotwords(Path(tmp) / "missing.txt"), [])

    def test_load_vocab_and_sentencepiece_join(self):
        with tempfile.TemporaryDirectory() as tmp:
            vocab_path = Path(tmp) / "vocab.txt"
            vocab_path.write_text("<blank> 0\n\u2581xin 1\n\u2581chào 2\n", encoding="utf-8")
            vocab = load_vocab(vocab_path)
            tokens = ctc_collapse([0, 1, 1, 0, 2, 0])
            text = "".join(vocab.get(t, "") for t in tokens).replace("\u2581", " ").strip()
            self.assertEqual(text, "xin chào")

    def test_verify_model_checks_manifest_and_checksums(self):
        spec = json.loads(Path(__file__).with_name("chunkformer-manifest.json").read_text())
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for name in ("encoder_chunk.int8.onnx", "ctc.int8.onnx", "onnx_config.json", "vocab.txt"):
                (root / name).write_text("dummy-" + name, encoding="utf-8")
            manifest = {**spec, "sha256": checksums(root)}
            (root / "manifest.json").write_text(json.dumps(manifest), encoding="utf-8")
            with patch("prepare_chunkformer.version", side_effect=lambda pkg: spec["runtime"][pkg]):
                loaded = verify_model(root)
                self.assertEqual(loaded["source"], spec["source"])
            # Tamper a file -> checksum mismatch
            (root / "vocab.txt").write_text("tampered", encoding="utf-8")
            with patch("prepare_chunkformer.version", side_effect=lambda pkg: spec["runtime"][pkg]):
                with self.assertRaises(ValueError):
                    verify_model(root)


class FakeManager:
    def __init__(self):
        self.data = [
            {
                "id": 3,
                "name": "Gipformer",
                "config_id": "vps_asr",
                "provider": "funasr",
                "json_data": json.dumps({"host": "asr", "port": "10096"}),
                "enabled": True,
                "is_default": True,
            }
        ]

    def rows(self):
        return [dict(r) for r in self.data]

    def api(self, method, path, body=None):
        if method == "POST" and path == "/api/admin/asr-configs":
            row = {"id": 99, **body}
            self.data.append(row)
            return {"data": dict(row)}
        raise AssertionError(f"Unexpected API call: {method} {path}")

    def set_default(self, target):
        for row in self.data:
            row["is_default"] = row["id"] == target["id"]


class ConfigureChunkFormerTests(unittest.TestCase):
    def test_activate_and_rollback(self):
        mgr = FakeManager()
        with tempfile.TemporaryDirectory() as tmp:
            state = Path(tmp) / "state.json"
            self.assertEqual(configure(mgr, "status", state), "vps_asr")
            self.assertEqual(configure(mgr, "activate", state), CONFIG_ID)
            self.assertEqual(configure(mgr, "status", state), CONFIG_ID)
            saved = json.loads(state.read_text())
            self.assertEqual(saved, {"previous_id": 3, "candidate_id": 99})
            created = next(r for r in mgr.rows() if r["config_id"] == CONFIG_ID)
            self.assertEqual(json.loads(created["json_data"]), SETTINGS)
            self.assertEqual(configure(mgr, "rollback", state), "vps_asr")
            self.assertEqual(configure(mgr, "status", state), "vps_asr")


class ChunkFormerBridgeTests(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.calls = []

        def recognize(pcm):
            self.calls.append(pcm)
            return "Xin chào Việt Nam"

        self.client = TestClient(TestServer(make_app(recognize, max_audio_bytes=3200),
                                            handler_cancellation=True))
        await self.client.start_server()

    async def asyncTearDown(self):
        await self.client.close()

    async def test_multiple_utterances_preserve_names_and_pcm(self):
        async with self.client.ws_connect("/") as ws:
            for name in ("robot-a", "robot-b"):
                await ws.send_json({
                    "is_speaking": True, "audio_fs": 16000,
                    "wav_name": name, "mode": "offline", "wav_format": "pcm",
                })
                await ws.send_bytes(b"\x01\x00" * 16)
                await ws.send_json({"is_speaking": False})
                result = await ws.receive_json()
                self.assertEqual(result["text"], "Xin chào Việt Nam")
                self.assertEqual(result["wav_name"], name)
                self.assertTrue(result["is_final"])
                self.assertEqual(result["mode"], "offline")
                self.assertIn("inference_ms", result["metrics"])
        self.assertEqual(self.calls, [b"\x01\x00" * 16] * 2)

    async def test_empty_does_not_call_model(self):
        async with self.client.ws_connect("/") as ws:
            await ws.send_json({"is_speaking": True})
            await ws.send_json({"is_speaking": False})
            self.assertEqual((await ws.receive_json())["text"], "")
        self.assertEqual(self.calls, [])

    async def assert_control_rejected(self, data, code):
        async with self.client.ws_connect("/") as ws:
            await ws.send_str(data)
            msg = await ws.receive()
            self.assertEqual(msg.type, WSMsgType.CLOSE)
            self.assertEqual(msg.data, code)

    async def test_invalid_control_and_format(self):
        for raw in ("[]", "broken", '{"is_speaking":1}', '{"is_speaking":true,"wav_name":[]}'):
            await self.assert_control_rejected(raw, 1007)
        for extra in ('"audio_fs":8000', '"wav_format":"wav"', '"mode":"online"'):
            await self.assert_control_rejected('{"is_speaking":true,' + extra + '}', 1003)

    async def test_audio_limit_and_health(self):
        async with self.client.ws_connect("/") as ws:
            await ws.send_json({"is_speaking": True})
            await ws.send_bytes(b"x" * 2000)
            await ws.send_bytes(b"x" * 2000)
            self.assertEqual((await ws.receive()).data, 1009)
        response = await self.client.get("/health")
        self.assertEqual(response.status, 200)
        self.assertTrue((await response.json())["ready"])

    async def test_connection_limit(self):
        client = TestClient(TestServer(make_app(lambda pcm: "ok", max_connections=1)))
        await client.start_server()
        try:
            async with client.ws_connect("/"):
                with self.assertRaises(WSServerHandshakeError) as caught:
                    await client.ws_connect("/")
                self.assertEqual(caught.exception.status, 503)
        finally:
            await client.close()

    async def test_parallel_workers_run_concurrently(self):
        import threading

        barrier = threading.Barrier(2, timeout=2.0)

        def recognize(pcm):
            barrier.wait()
            return "song song"

        client = TestClient(TestServer(make_app(recognize, workers=2, capacity=4, keepwarm_interval_s=0)))
        await client.start_server()
        try:
            async def call_once(name):
                async with client.ws_connect("/") as ws:
                    await ws.send_json({"is_speaking": True, "wav_name": name})
                    await ws.send_bytes(b"\x01\x00" * 16)
                    await ws.send_json({"is_speaking": False})
                    return (await ws.receive_json())["text"]

            results = await asyncio.gather(call_once("r1"), call_once("r2"))
            self.assertEqual(results, ["song song", "song song"])
        finally:
            await client.close()


if __name__ == "__main__":
    unittest.main()
