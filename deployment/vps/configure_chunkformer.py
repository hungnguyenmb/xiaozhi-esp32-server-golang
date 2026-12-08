"""Chuyển/quay lui ASR mặc định sang ChunkFormer bằng API Manager; không ghi trực tiếp SQLite."""

import argparse
import json
from pathlib import Path

from configure_phowhisper import Manager, default, save_state

CONFIG_ID = "chunkformer_ctc_large_vie_int8"
SETTINGS = {
    "host": "asr-chunkformer",
    "port": "10096",
    "mode": "offline",
    "sample_rate": 16000,
    "chunk_size": [5, 10, 5],
    "chunk_interval": 10,
    "max_connections": 16,
    "timeout": 30,
    "auto_end": False,
}


def configure(manager, action, saved):
    rows = manager.rows()
    current = default(rows)
    if action == "status":
        return current["config_id"]
    if action == "rollback":
        state = json.loads(saved.read_text())
        previous = next(row for row in rows if row["id"] == state["previous_id"])
        if current["id"] not in (previous["id"], state["candidate_id"]):
            raise ValueError("Default changed outside this rollout; refuse to overwrite")
        manager.set_default(previous)
        if default(manager.rows())["id"] != previous["id"]:
            raise RuntimeError("ASR rollback verification failed")
        return previous["config_id"]
    if current["config_id"] == CONFIG_ID:
        raise ValueError("ChunkFormer already active; rollback before another rollout")
    candidate = next((row for row in rows if row["config_id"] == CONFIG_ID), None)
    if candidate is None:
        candidate = manager.api("POST", "/api/admin/asr-configs", {
            "name": "ChunkFormer CTC Large Vie INT8 CPU",
            "config_id": CONFIG_ID,
            "provider": "funasr",
            "json_data": json.dumps(SETTINGS),
            "enabled": True,
            "is_default": False,
        })["data"]
    if candidate["provider"] != "funasr" or json.loads(candidate["json_data"]) != SETTINGS:
        raise ValueError("Existing ChunkFormer config differs; inspect before activation")
    if default(manager.rows())["id"] != current["id"]:
        raise ValueError("ASR default changed while preparing candidate")
    save_state(saved, {"previous_id": current["id"], "candidate_id": candidate["id"]})
    try:
        manager.set_default(candidate)
        if default(manager.rows())["id"] != candidate["id"]:
            raise RuntimeError("ASR activation verification failed")
    except Exception:
        manager.set_default(current)
        raise
    return CONFIG_ID


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["status", "activate", "rollback"])
    parser.add_argument("--state", type=Path, required=True)
    parser.add_argument("--credentials", type=Path, default=Path("/root/.config/xiaozhi-go/admin.json"))
    args = parser.parse_args()
    manager = Manager(json.loads(args.credentials.read_text()))
    print("ASR_DEFAULT", configure(manager, args.action, args.state))
