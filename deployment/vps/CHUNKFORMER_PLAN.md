# Kế hoạch và bàn giao thử nghiệm ChunkFormer ASR — 2026-12-08

## Mục tiêu và phạm vi
- Thử nghiệm `khanhld/chunkformer-ctc-large-vie` (revision `311fc03558a895dc2b32957f2fb4236c7fb1455b`), export ONNX cache-aware chunk encoder (`chunk=64, left=128, right=16`) bằng `khanld/chunkformer` (revision `24b12583947d2338bb39f005637ee43a64c364e7`) và lượng tử hóa động `MatMul` sang `QUInt8` (`encoder_chunk.int8.onnx`, `ctc.int8.onnx`).
- Runtime chạy bằng `onnxruntime==1.22.1` + `kaldi-native-fbank==1.22.3` (không nạp PyTorch trong container runtime), phục vụ giao thức FunASR offline WebSocket trên mạng nội bộ Docker (`asr-chunkformer:10096`), không mở cổng host.
- Giữ nguyên `asr` (Gipformer mặc định), `backend` Go, `tts` VieNeu, `gateway`, firmware và `compose.yaml` gốc.

## Danh sách file
- `deployment/vps/chunkformer-manifest.json`
- `deployment/vps/requirements.chunkformer.txt`
- `deployment/vps/Dockerfile.chunkformer` & `Dockerfile.chunkformer.dockerignore`
- `deployment/vps/compose.chunkformer.yaml`
- `deployment/vps/prepare_chunkformer.py`
- `deployment/vps/chunkformer_bridge.py`
- `deployment/vps/configure_chunkformer.py`
- `deployment/vps/deploy_chunkformer.py`
- `deployment/vps/test_chunkformer_bridge.py`
- `.github/workflows/deploy-chunkformer.yml`

## Quy trình phát hành và nghiệm thu
1. **CI trên nhánh `feat/chunkformer-asr`**: chạy unit/contract tests, validate Compose overlay, export ONNX INT8 trong Docker Linux, kiểm tra parity `kaldi-native-fbank` vs `torchaudio.compliance.kaldi.fbank`, warm-up runtime và test WebSocket trên mẫu speech/silence thật. Không deploy VPS khi push/PR.
2. **Merge sang `production` & chạy `trial`**: trong GitHub Actions → `ChunkFormer ASR (CI and explicit deployment)` → **Run workflow**, nhánh `production`, action `trial`. Dựng sidecar tại `runtime/chunkformer-releases/<release_id>`, không đổi ASR mặc định.
3. **Chạy `benchmark`**: action `benchmark` từ nhánh `production` để so A/B trực tiếp với Gipformer trên `runtime/asr-benchmark/suite.json` (concurrency 1/2/4) và bộ mẫu giọng vùng miền/capture thật (giữ riêng trên VPS).
4. **Tiêu chí Go/No-Go trước `activate`**:
   - WER FLEURS ≤ 4.0% và cải thiện rõ trên giọng Bắc–Trung–Nam / từ hiếm.
   - p95 tải đơn ≤ 0.8s (lý tưởng ≤ 0.5s), p95 tải 4 luồng ≤ 2.0s, không gây hụt tiếng TTS VieNeu.
   - RAM container < 2.5 GiB; không tệ hơn Gipformer trên mẫu silence/noise.
5. **Activate & Rollback**:
   - `activate` bắt buộc có `benchmark_run` HTTPS URL; tạo config `chunkformer_ctc_large_vie_int8` qua `/api/admin/asr-configs`, lưu ID cũ tại `runtime/chunkformer-asr-state.json`.
   - `rollback` trả mặc định về Gipformer (`vps_asr`) qua Manager API và xác minh smoke test + TLS/OTA/WSS.
