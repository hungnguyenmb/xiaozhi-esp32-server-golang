"""Tạo/kiểm tra artifact ChunkFormer ONNX INT8, không tải model trong request ASR."""

import argparse
import hashlib
import json
import shutil
import subprocess
import tempfile
from importlib.metadata import version
from pathlib import Path

REQUIRED_FILES = {
    "encoder_chunk.int8.onnx",
    "ctc.int8.onnx",
    "onnx_config.json",
    "vocab.txt",
}


def checksums(root):
    result = {}
    for path in sorted(root.rglob("*")):
        if path.is_file() and path.name != "manifest.json":
            with path.open("rb") as stream:
                result[path.relative_to(root).as_posix()] = hashlib.file_digest(stream, "sha256").hexdigest()
    return result


def verify_model(root):
    root = Path(root)
    manifest = json.loads((root / "manifest.json").read_text())
    expected = json.loads(Path(__file__).with_name("chunkformer-manifest.json").read_text())
    for key in (
        "source",
        "revision",
        "exporter_repo",
        "exporter_revision",
        "quantization",
        "chunk_config",
        "language",
        "runtime",
        "conversion",
    ):
        if manifest[key] != expected[key]:
            raise ValueError(f"Model manifest mismatch: {key}")
    if not REQUIRED_FILES <= manifest["sha256"].keys():
        raise ValueError("Incomplete ChunkFormer model artifact")
    if checksums(root) != manifest["sha256"]:
        raise ValueError("Model checksum mismatch")
    for package, required in expected["runtime"].items():
        if version(package).split("+")[0] != required:
            raise ValueError(f"Runtime version mismatch: {package}")
    return manifest


def _verify_fbank_parity():
    """Verify kaldi-native-fbank matches torchaudio.compliance.kaldi.fbank."""
    import numpy as np
    import torch
    import torchaudio.compliance.kaldi as kaldi
    from chunkformer_bridge import extract_fbank

    rng = np.random.default_rng(20261208)
    pcm_i16 = rng.integers(-12000, 12000, size=16000, dtype="<i2")
    ref = kaldi.fbank(
        torch.as_tensor(pcm_i16.astype(np.float32)).unsqueeze(0),
        num_mel_bins=80,
        frame_length=25,
        frame_shift=10,
        dither=0.0,
        energy_floor=0.0,
        sample_frequency=16000,
    ).numpy()
    actual = extract_fbank(pcm_i16.tobytes(), sample_rate=16000, num_mel_bins=80, frame_length=25, frame_shift=10)
    if actual.shape != ref.shape:
        raise RuntimeError(f"Fbank shape mismatch: {actual.shape} vs {ref.shape}")
    max_diff = float(np.max(np.abs(actual - ref)))
    if max_diff > 1e-2:
        raise RuntimeError(f"Fbank parity drift too high: max_diff={max_diff}")
    print(f"FBANK_PARITY_OK shape={actual.shape} max_diff={max_diff:.6f}")


def convert(output):
    from huggingface_hub import snapshot_download
    from onnxruntime.quantization import QuantType, quantize_dynamic

    output = Path(output)
    output.mkdir(parents=True, exist_ok=True)
    spec = json.loads(Path(__file__).with_name("chunkformer-manifest.json").read_text())
    for package, required in {**spec["runtime"], **spec["conversion"]}.items():
        if version(package).split("+")[0] != required:
            raise ValueError(f"Conversion version mismatch: {package} ({version(package)} != {required})")

    _verify_fbank_parity()

    source = snapshot_download(
        repo_id=spec["source"],
        revision=spec["revision"],
        allow_patterns=["config.yaml", "global_cmvn", "pytorch_model.bin", "vocab.txt", "*.json"],
    )

    chunk_cfg = spec["chunk_config"]
    with tempfile.TemporaryDirectory(prefix="chunkformer-fp32-") as tmp:
        fp32_dir = Path(tmp)
        subprocess.run(
            [
                "python",
                "/opt/chunkformer/tools/export_onnx.py",
                "--checkpoint",
                source,
                "--streaming",
                "--chunk-size",
                str(chunk_cfg["chunk_size"]),
                "--left-context",
                str(chunk_cfg["left_context"]),
                "--right-context",
                str(chunk_cfg["right_context"]),
                "--out-dir",
                str(fp32_dir),
            ],
            check=True,
        )
        for name in ("encoder_chunk", "ctc"):
            src_onnx = fp32_dir / f"{name}.onnx"
            dst_onnx = output / f"{name}.int8.onnx"
            quantize_dynamic(
                model_input=str(src_onnx),
                model_output=str(dst_onnx),
                weight_type=QuantType.QUInt8,
                op_types_to_quantize=["MatMul"],
            )
        for name in ("onnx_config.json", "vocab.txt"):
            shutil.copyfile(fp32_dir / name, output / name)

    spec["sha256"] = checksums(output)
    (output / "manifest.json").write_text(json.dumps(spec, indent=2) + "\n")
    verify_model(output)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["convert", "verify"])
    parser.add_argument("directory", type=Path)
    args = parser.parse_args()
    if args.action == "convert":
        convert(args.directory)
    else:
        verify_model(args.directory)
    print("MODEL_OK")
