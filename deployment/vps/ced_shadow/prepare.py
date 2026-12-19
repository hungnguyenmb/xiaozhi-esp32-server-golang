"""Build a candidate from the verified live bridge, preserving its ASR customizations."""
from pathlib import Path
import sys

source = Path(sys.argv[1]).read_text()
start = source.index("            tag = audio_guard.classify(pcm)")
end = source.index("        feats = extract_fbank(", start)
source = source[:start] + "            audio_guard.observe(pcm, enh_ms, len(samples) in (8000, 16000) and bool((samples == 2).all()))\n" + source[end:]
source = source.replace("from audio_guard import AudioGuard", "from ced_shadow import ShadowGuard")
source = source.replace("audio_guard = AudioGuard(", "audio_guard = ShadowGuard(")
assert "audio_guard = ShadowGuard(" in source and "audio_guard.classify(" not in source
compile(source, "chunkformer_bridge.py", "exec")
Path(sys.argv[2]).write_text(source)
