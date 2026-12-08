"""Unit tests cho configure_vieneu_cloud.py (không cần mạng hoặc secret thật)."""

import json
import tempfile
import unittest
from pathlib import Path

from configure_vieneu_cloud import (
    CONFIG_ID,
    build_tts_settings,
    configure_tts,
    load_env_file,
    scale_pools,
)


class FakeManager:
    def __init__(self):
        self.rows = [
            {
                "id": 10,
                "type": "tts",
                "name": "VieNeu Nano CPU",
                "config_id": "vieneu_tts",
                "provider": "openai",
                "json_data": json.dumps({"api_url": "http://tts:8000/v1/audio/speech"}),
                "enabled": True,
                "is_default": True,
            },
            {
                "id": 2,
                "type": "vad",
                "name": "TEN VAD",
                "config_id": "ten_vad",
                "provider": "ten_vad",
                "json_data": json.dumps({"hop_size": 512, "threshold": 0.4, "pool_size": 4}),
                "enabled": True,
                "is_default": True,
            },
            {
                "id": 13,
                "type": "asr",
                "name": "ChunkFormer",
                "config_id": "chunkformer_ctc_large_vie_int8",
                "provider": "funasr",
                "json_data": json.dumps({"host": "asr-chunkformer", "port": "10096", "max_connections": 4}),
                "enabled": True,
                "is_default": True,
            },
        ]

    def api(self, method, path, body=None):
        if method == "GET" and path == "/api/admin/configs":
            return {"data": [dict(r) for r in self.rows]}
        if method == "POST" and path == "/api/admin/configs":
            row = {"id": 55, **body}
            self.rows.append(row)
            return {"data": dict(row)}
        if method == "PUT" and path.startswith("/api/admin/configs/"):
            target_id = int(path.rsplit("/", 1)[-1])
            target = next(r for r in self.rows if r["id"] == target_id)
            if body.get("is_default"):
                for r in self.rows:
                    if r["type"] == target["type"]:
                        r["is_default"] = False
            target.update(body)
            return {"data": dict(target)}
        if method == "PUT" and path.startswith("/api/admin/asr-configs/"):
            target_id = int(path.rsplit("/", 1)[-1])
            target = next(r for r in self.rows if r["id"] == target_id)
            target.update(body)
            return {"data": dict(target)}
        raise AssertionError(f"Unexpected call: {method} {path}")


class ConfigureVieNeuCloudTests(unittest.TestCase):
    def test_env_loading_and_settings(self):
        with tempfile.TemporaryDirectory() as tmp:
            env_path = Path(tmp) / "vieneu_cloud.env"
            env_path.write_text(
                "# comment\nVIENEU_CLOUD_API_KEY=vn_test_abc\nVIENEU_CLOUD_VOICE=tuong-vy\n",
                encoding="utf-8",
            )
            env = load_env_file(env_path)
            settings = build_tts_settings(env)
            self.assertEqual(settings["api_key"], "vn_test_abc")
            self.assertEqual(settings["voice"], "tuong-vy")
            self.assertEqual(settings["max_concurrency"], 24)
            self.assertEqual(settings["max_retries"], 2)

    def test_activate_rollback_and_scale_pools(self):
        mgr = FakeManager()
        with tempfile.TemporaryDirectory() as tmp:
            state = Path(tmp) / "tts-state.json"
            self.assertEqual(configure_tts(mgr, "status", state), "vieneu_tts")
            settings = build_tts_settings({"VIENEU_CLOUD_API_KEY": "vn_test_123"})
            self.assertEqual(configure_tts(mgr, "activate", state, settings=settings), CONFIG_ID)
            self.assertEqual(configure_tts(mgr, "status", state), CONFIG_ID)
            self.assertEqual(configure_tts(mgr, "rollback", state), "vieneu_tts")
            self.assertEqual(configure_tts(mgr, "status", state), "vieneu_tts")

            scaled = scale_pools(mgr, vad_pool_size=16, asr_max_connections=16)
            self.assertEqual(scaled, ["vad.pool_size=16", "asr.max_connections=16"])
            vad_row = next(r for r in mgr.rows if r["type"] == "vad")
            asr_row = next(r for r in mgr.rows if r["type"] == "asr")
            self.assertEqual(json.loads(vad_row["json_data"])["pool_size"], 16)
            self.assertEqual(json.loads(asr_row["json_data"])["max_connections"], 16)


if __name__ == "__main__":
    unittest.main()
