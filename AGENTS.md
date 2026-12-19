# Hướng dẫn tiếp tục dự án Xiaozhi Go

## Môi trường Production hiện tại (Cập nhật 2026-12-19)

- **VPS Production duy nhất**: `180.93.42.96` (VPS Siêu Tốc — Ubuntu 24.04.1 LTS, 6 vCPU AMD Ryzen 9 9950X, 11 GiB RAM + 4 GiB Swap, 69 GB NVMe). **VPS chỉ chạy chuyên biệt cho Xiaozhi Go + VieNeu-TTS + ChunkFormer ASR** (3 dự án game `sandau3d`/`lachong`/`daichien` đã gỡ khỏi VPS này và giữ nguyên trên VPS cũ `194.233.73.211`; `donhang.hungnguyenaistem.online` chạy trên VPS riêng `116.118.44.16`).
- **Kết nối SSH**: `ssh -i ~/.ssh/antigravity_key -o BatchMode=yes root@180.93.42.96`
- **Tên miền Production**:
  - Admin Console: `https://adminzeroone.hungnguyenaistem.online/` (Nginx host -> `127.0.0.1:8080`, static frontend tại `/opt/docker/antigravity/xiaozhi-go/frontend/current`)
  - OTA & WebSocket: `https://otazeroone.hungnguyenaistem.online/xiaozhi/ota/` và `wss://otazeroone.hungnguyenaistem.online/xiaozhi/v1/` (Nginx host -> `127.0.0.1:8989`)
- **Docker Stack** (`/opt/docker/antigravity/xiaozhi-go/`, subnet cố định `172.18.0.0/16`, gateway `172.18.0.1`):
  - `xiaozhi-go-backend-1` (`xiaozhi-go-local:0.6.5`, cổng `127.0.0.1:8080`)
  - `xiaozhi-go-gateway-1` (`nginx:1.28-alpine`, cổng `0.0.0.0:8989`)
  - `xiaozhi-go-asr-chunkformer-1` (`CHUNKFORMER_MAX_CONNECTIONS=128`, `CHUNKFORMER_QUEUE_CAPACITY=32`, `CHUNKFORMER_HOTWORD_WEIGHT=1.5`, mount `/opt/docker/antigravity/xiaozhi-go/runtime/audio-guard:/audio-guard:ro` và `chunkformer_bridge.py:ro`; `hotwords.txt` chỉ giữ `Tam Quốc`, `Gia Cát Lượng`, `Tiểu Trí`)
- **TTS Pipeline (VieNeu v3 Turbo Local 3-Worker Pool + Cloud V4 Overflow)** (`/opt/vieneu-openai-api/`):
  - 3 worker systemd: `vieneu-worker@8011`, `vieneu-worker@8012`, `vieneu-worker@8013` (`worker.py`, `OMP_NUM_THREADS=2`, `MemoryMax=3G`, `VIENEU_TRAIL_SILENCE_MS=350`, fade-out 15 ms, 27 giọng nói gồm clone `giacatluong` & `long_tieng_phim` trong `/opt/vieneu-openai-api/voices/clones.json`).
  - Smart Router systemd: `vieneu-openai-api.service` (`router.py` tại `172.18.0.1:8010`, cung cấp `/vieneu/v1/audio/speech` và `/vieneu/v1/voices`). Phân tầng ưu tiên 2 mức (`VIENEU_HIGH_WAIT_MS=1000`, `VIENEU_NORMAL_MIN_WAIT_MS=1000`, `VIENEU_NORMAL_MAX_WAIT_MS=2000`), tự tràn sang VieNeu Cloud V4 (`the-anh`) khi quá tải và có Cloud-to-Local rescue fallback (15 s).
  - Backend Go (`internal/app/server/chat/tts.go`, `internal/domain/tts/openai/openai.go`, `internal/util/tts_meta.go`): JIT lookahead `5000 ms`, gửi header ưu tiên cho router.
  - Cấu hình trong `runtime/data/xiaozhi.db`: mặc định `vieneu_tts` (`http://172.18.0.1:8010/vieneu/v1/audio/speech`), dự phòng `vieneu_cloud_v4` và `vps_tts` (Edge).
- **RÀNG BUỘC BẮT BUỘC về ký tự cử chỉ robot**: Người dùng cố ý yêu cầu LLM sinh các ký tự cảm xúc/cử chỉ (`=))`, `:)`, `:(`, `>:(`, `:?!`, `:?`, `...`, `. .`, `~*~`, `:)^`, `:(~`, `<-`, `->`, `^^`, `__`, `<>`, `><`) để ESP32 nhận và thực hiện cử chỉ vật lý. **TUYỆT ĐỐI KHÔNG** bỏ các ký tự này khỏi prompt LLM hay `sentence_start` gửi xuống robot; việc lọc ký tự chỉ được thực hiện trong `sanitize_tts_text()` của `router.py` trước khi tổng hợp TTS (chuỗi chỉ có ký tự sẽ trả WAV im lặng 60 ms `silent-stripped`).
- **ASR & Audio Preprocess hiện tại**:
  - `runtime/config/main_config.yaml`: `chat.audio_preprocess` bật `mode: enforce`, `denoise: false` (RNNoise tắt vì làm tụt biên độ giọng nói 35–100×), `start: 0.45`, `continue: 0.28`, `strong: 0.68`, `pre_roll_ms: 500` (tăng từ 200 ms để không nuốt âm đầu nhẹ như `"em"`, đã cấu hình được trong `frontend.go`/`audio_preprocess.go`).
  - Trong `asr-chunkformer`: bật `AUDIO_GUARD_GTCRN=1` (`wet=0.75`) để lọc nhiễu nền 16 kHz và bộ lọc hậu kiểm hallucination đơn từ trong `chunkformer_bridge.py`. **Giữ `AUDIO_GUARD_TAGGER=0`** (CED-Tiny không tương thích đặc trưng Mel với mic ESP32 và từng chặn nhầm giọng nói thật).
- **OTA Activation**: Đã sửa lỗi `HTTP 400` khi ESP32 gửi payload phẳng/`{}` (`ota.go`, `device_activation.go`, commit `38d2a6fc`).
- **UFW Firewall**: Đang bật (`default deny incoming`; mở `22`, `80`, `443`, `8989`, và `172.18.0.0/16 -> 8010`).
- **GitHub Actions**: Nhớ đảm bảo Secret `VPS_HOST` trên GitHub repository đã cập nhật sang `180.93.42.96`.

---

## Lịch sử bàn giao trước đó (VPS cũ 194.233.73.211)

- Đọc `DEPLOYMENT_GUIDE.md` trước mọi thay đổi liên quan triển khai. Người dùng yêu cầu deploy qua GitHub Actions; không deploy thủ công để bỏ qua pipeline. Deploy VPS từ nhánh `production`; nhánh tính năng dùng phát triển/CI.
- Công việc PhoWhisper đang ở nhánh `feat/phowhisper-asr`. Đọc `deployment/vps/PHOWHISPER_PLAN.md` để biết hiện trạng, file dự kiến, checklist, tiêu chí đo và rollback trước khi code.
- Kế hoạch là tài liệu bàn giao; không tự coi các bước chưa làm là đã được kiểm thử hoặc đã được phép phát hành production.
- Giữ Gipformer để quay lui. Không đổi firmware, LLM, TTS, dữ liệu thiết bị hoặc tài khoản ngoài phạm vi ASR.
- Cập nhật tiến độ thực và giới hạn kiểm chứng trong kế hoạch/task khi bàn giao cho agent khác. Không đưa secrets, model weights hoặc audio cá nhân lên Git.
- Quyết định ngày 2026-11-23: giữ Gipformer mặc định sau khi thử PhoWhisper-base/small. Đọc `deployment/vps/PHOWHISPER_EVALUATION_20261123.md` trước khi đề xuất activate; cả hai chưa tốt hơn trên VPS hiện tại.

- Chẩn đoán mic/VAD/ASR: đọc `deployment/vps/AUDIO_DIAGNOSTICS.md`. Log metadata bật qua chat.audio_diagnostics, mặc định mã nguồn tắt; trạng thái deploy/bật runtime ghi tại AUDIO_DIAGNOSTICS.md, chưa nghiệm thu robot thật.

- Ghi âm đầy đủ: đọc `deployment/vps/FULL_AUDIO_CAPTURE.md`. Người dùng cho phép lưu toàn bộ mic/output server nhận/gửi; không tự xóa recordings, không đưa audio/WAV vào Git. Kiểm tra trạng thái bật runtime trong tài liệu; không nhầm packet nhận được với ghi mic phần cứng 24/7.

- Ngày 2026-11-23 đã bật audio_capture trên VPS qua Actions 45199579444, probe packet/WAV đạt. Dữ liệu riêng nằm runtime/storage/audio-captures; không tự xóa/đưa lên Git. Đã có phân tích audio thật và xác nhận false positives sau câu đầu; đọc ECHO_DIAGNOSIS_20261123.md và FULL_AUDIO_CAPTURE.md.

- Kế hoạch ngắt lời bằng keyword cục bộ và sửa auto-listen: `deployment/vps/WAKE_WORD_INTERRUPT_PLAN.md`. Người dùng xác nhận firmware zero-one và chọn sửa backend trước; xem mục điều chỉnh phạm vi ở đầu kế hoạch, không tự sửa/flash firmware.

- Quyết định mới: giữ nguyên firmware zero-one, ưu tiên sửa Go backend vì người dùng xác nhận firmware chạy tốt với server Xiaozhi. Phần firmware trong WAKE_WORD_INTERRUPT_PLAN.md đã hoãn; đọc mục điều chỉnh phạm vi ở đầu kế hoạch. Không tự build/flash firmware cho đợt này.

- Backend ASR gate: đọc `deployment/vps/ASR_INPUT_GATE.md`. Đã deploy backend gate qua Actions 45226377103, giữ firmware; frame có epoch, auto-resume guard và snapshot trước reset. Chưa coi hiệu quả robot thật đã được nghiệm thu; trạng thái phát hành ghi trong tài liệu này.

- Backend gate hiện enabled=true/post_tts_guard_ms=300, capture/diagnostics giữ bật. CI/health/probe đạt, robot thật sau rollout còn chờ; đọc ASR_INPUT_GATE.md và không tự flash firmware/đổi model.

- Kế hoạch lọc nhiễu backend ngày2026-11-24: deployment/vps/BACKEND_NOISE_SUPPRESSION_PLAN.md. Chưa code/deploy; giữ câu ngắn/lời nhỏ và speech+noise là tiêu chí bắt buộc. Đọc trước khi điều chỉnh VAD hoặc thêm denoiser; không chốt threshold0.6 từ replay đơn giản.

- Đang triển khai nhánh feat/backend-noise-suppression: đọc deployment/vps/BACKEND_NOISE_SUPPRESSION.md (cấu hình off/shadow/enforce, native build, replay, số đo và phần chưa đạt) cùng kế hoạch. Chưa merge/deploy; không tự bật enforce hoặc đổi firmware.

- Code lọc nhiễu đã push feat/backend-noise-suppression (72e2cf03), CI Linux45315184231 đạt. Chưa merge/deploy; còn nghiệm thu câu ngắn/giọng nhỏ/robot thật và CPU VPS. Xem BACKEND_NOISE_SUPPRESSION.md trước tiếp tục; mặc định lọc vẫn off.

- Runtime mới nhất2026-11-24: PR17 merge production5d5cceb6, Actions45316196051 deploy thành công/bật audio_preprocess=enforce theo yêu cầu người dùng để thử robot. Gate300 ms/diagnostics/capture giữ bật; health/native/OTA/WSS/admin đạt. Chưa nghiệm thu mic thật. Đọc mục phát hành cuối BACKEND_NOISE_SUPPRESSION.md trước check log/tuning; các ghi chú off/chưa deploy phía trên là lịch sử.

- Kiểm tra mic thật sau enforce: deployment/vps/NOISE_ROBOT_TEST_20261124.md. Native chạy nhưng còn false positives; AlignToolMessages nhân đôi assistant khi2 tool calls gây OpenAI400, handler còn đọc lỗi kỹ thuật ra loa. Lượt check log chưa sửa code/config; ưu tiên xử lý hai lỗi riêng, không blacklist từ ngắn.

- Đang sửa nhánh fix/tool-history-error-speech: TOOL_HISTORY_ERROR_FIX.md ghi regression, contiguous tool-round normalization, UUID32 cho persistence và silent provider errors. Người dùng đã yêu cầu deploy qua Actions; không đổi noise frontend/firmware. Chờ trạng thái CI/deploy trong tài liệu trước kết luận đã phát hành.

- Mới nhất2026-11-24: PR19/production27e0b975, Actions45322232698 đã deploy sửa tool-history/UUID32/silent provider errors. CI45321517370/45321746615 đạt, health/native/TLS/OTA/WSS/admin đạt; config không đổi (noise=enforce/gate300 ms/capture/diagnostics). Đọc TOOL_HISTORY_ERROR_FIX.md trước tiếp tục; chờ test robot đa tool thật, false-positive audio vẫn chưa sửa.
