"""Chuyển/quay lui TTS mặc định sang VieNeu Cloud API V4 và mở rộng pool VAD/ASR cho đa robot."""

import argparse
import json
from pathlib import Path

from configure_phowhisper import Manager, default, save_state

CONFIG_ID = "vieneu_cloud_v4"
DEFAULT_API_URL = "https://api.vieneu.io/api/v1/audio/speech"
DEFAULT_MODEL = "vieneu-v4"
DEFAULT_VOICE = "nho-ngot-ngao"


def load_env_file(path):
    values = {}
    for line in Path(path).read_text(encoding="utf-8").splitlines():
        item = line.strip()
        if not item or item.startswith("#") or "=" not in item:
            continue
        key, val = item.split("=", 1)
        values[key.strip()] = val.strip().strip('"').strip("'")
    return values


def build_tts_settings(env_values, *, voice=None, max_concurrency=24, max_retries=2):
    api_key = env_values.get("VIENEU_CLOUD_API_KEY", "").strip()
    if not api_key:
        raise ValueError("Missing VIENEU_CLOUD_API_KEY in env file")
    selected_voice = (voice or env_values.get("VIENEU_CLOUD_VOICE") or DEFAULT_VOICE).strip()
    return {
        "api_url": env_values.get("VIENEU_CLOUD_API_URL", DEFAULT_API_URL).strip(),
        "api_key": api_key,
        "model": env_values.get("VIENEU_CLOUD_MODEL", DEFAULT_MODEL).strip(),
        "voice": selected_voice,
        "response_format": env_values.get("VIENEU_CLOUD_FORMAT", "mp3").strip(),
        "speed": float(env_values.get("VIENEU_CLOUD_SPEED", "1.0")),
        "stream": False,
        "max_concurrency": int(env_values.get("VIENEU_CLOUD_MAX_CONCURRENCY", str(max_concurrency))),
        "max_retries": int(env_values.get("VIENEU_CLOUD_MAX_RETRIES", str(max_retries))),
    }


def _tts_rows(manager):
    return [r for r in manager.api("GET", "/api/admin/configs")["data"] if r.get("type") == "tts"]


def _set_tts_default(manager, row):
    body = {
        "name": row["name"],
        "provider": row["provider"],
        "json_data": row["json_data"],
        "enabled": True,
        "is_default": True,
    }
    manager.api("PUT", f"/api/admin/configs/{row['id']}", body)


def configure_tts(manager, action, saved, *, settings=None, display_name=None):
    rows = _tts_rows(manager)
    current = default(rows)
    if action == "status":
        return current["config_id"]
    if action == "rollback":
        state = json.loads(saved.read_text(encoding="utf-8"))
        previous = next(row for row in rows if row["id"] == state["previous_id"])
        if current["id"] not in (previous["id"], state["candidate_id"]):
            raise ValueError("TTS default changed outside this rollout; refuse to overwrite")
        _set_tts_default(manager, previous)
        if default(_tts_rows(manager))["id"] != previous["id"]:
            raise RuntimeError("TTS rollback verification failed")
        return previous["config_id"]

    if not settings:
        raise ValueError("TTS settings required for activation")
    name = display_name or f"VieNeu Cloud V4 — {settings['voice']}"
    json_payload = json.dumps(settings, ensure_ascii=False)
    candidate = next((row for row in rows if row["config_id"] == CONFIG_ID), None)
    if candidate is None:
        candidate = manager.api("POST", "/api/admin/configs", {
            "type": "tts",
            "name": name,
            "config_id": CONFIG_ID,
            "provider": "openai",
            "json_data": json_payload,
            "enabled": True,
            "is_default": False,
        })["data"]
    else:
        candidate = {**candidate, "name": name, "provider": "openai", "json_data": json_payload}
    save_state(saved, {"previous_id": current["id"], "candidate_id": candidate["id"]})
    try:
        _set_tts_default(manager, candidate)
        if default(_tts_rows(manager))["id"] != candidate["id"]:
            raise RuntimeError("TTS activation verification failed")
    except Exception:
        _set_tts_default(manager, current)
        raise
    return CONFIG_ID


def scale_pools(manager, *, vad_pool_size=16, asr_max_connections=16):
    """Mở rộng pool TEN-VAD và ASR max_connections trong Manager để tận dụng CPU sau khi tắt TTS local."""
    updated = []
    all_rows = manager.api("GET", "/api/admin/configs")["data"]
    for row in all_rows:
        if row.get("type") == "vad" and row.get("is_default") and row.get("provider") == "ten_vad":
            data = json.loads(row["json_data"])
            if int(data.get("pool_size", 0)) < vad_pool_size:
                data["pool_size"] = vad_pool_size
                manager.api("PUT", f"/api/admin/configs/{row['id']}", {
                    "name": row["name"],
                    "provider": row["provider"],
                    "json_data": json.dumps(data, ensure_ascii=False),
                    "enabled": row["enabled"],
                    "is_default": row["is_default"],
                })
                updated.append(f"vad.pool_size={vad_pool_size}")
        elif row.get("type") == "asr" and row.get("is_default") and row.get("provider") == "funasr":
            data = json.loads(row["json_data"])
            if int(data.get("max_connections", 0)) < asr_max_connections:
                data["max_connections"] = asr_max_connections
                manager.api("PUT", f"/api/admin/asr-configs/{row['id']}", {
                    "name": row["name"],
                    "config_id": row["config_id"],
                    "provider": row["provider"],
                    "json_data": json.dumps(data, ensure_ascii=False),
                    "enabled": row["enabled"],
                    "is_default": row["is_default"],
                })
                updated.append(f"asr.max_connections={asr_max_connections}")
    return updated


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["status", "activate", "rollback", "scale-pools"])
    parser.add_argument("--state", type=Path, default=Path("/opt/docker/antigravity/xiaozhi-go/runtime/vieneu-cloud-tts-state.json"))
    parser.add_argument("--env-file", type=Path, default=Path("/root/.config/xiaozhi-go/vieneu_cloud.env"))
    parser.add_argument("--credentials", type=Path, default=Path("/root/.config/xiaozhi-go/admin.json"))
    parser.add_argument("--voice", default=None)
    args = parser.parse_args()
    manager = Manager(json.loads(args.credentials.read_text(encoding="utf-8")))
    if args.action == "scale-pools":
        print("SCALED", scale_pools(manager))
    elif args.action == "activate":
        settings = build_tts_settings(load_env_file(args.env_file), voice=args.voice)
        print("TTS_DEFAULT", configure_tts(manager, "activate", args.state, settings=settings))
    else:
        print("TTS_DEFAULT", configure_tts(manager, args.action, args.state))
