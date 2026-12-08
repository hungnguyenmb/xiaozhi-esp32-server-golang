# Kế hoạch tích hợp VieNeu Cloud API & mở rộng tải đa robot trên 1 VPS

- **Nhánh thử nghiệm**: `feat/vieneu-cloud-tts-scale` (tạo từ `origin/production`).
- **Mục tiêu**:
  1. Chuyển TTS từ self-host `xiaozhi-go-tts-1` (VieNeu v3nano CPU, đang chiếm 4 vCPU + 2.41 GiB RAM) sang **VieNeu Cloud API V4** (`https://api.vieneu.io/api/v1/audio/speech`).
  2. Tối ưu lớp gọi API & toàn bộ đường ống (HTTP pool, 429/503 backoff, concurrency limiter, key pool, gom câu tối ưu chi phí 50 ký tự, tăng worker ChunkFormer & pool TEN-VAD) để đúng **1 VPS (`6 vCPU / 12 GB RAM`)** gánh được **8 – 12 robot nói đồng thời** và **40 – 80 robot dùng luân phiên**.
  3. Gỡ bỏ hoàn toàn container `xiaozhi-go-tts-1` trên VPS sau khi nghiệm thu đạt.

---

## Giai đoạn 1 — Tối ưu OpenAI TTS Provider cho đa robot (`internal/domain/tts/openai/openai.go`)
1. **Mở rộng HTTP Connection Pool**:
   - Nâng `MaxIdleConnsPerHost` từ `10` → `64` (kèm HTTP/2 keep-alive) để nhiều robot tái sử dụng kết nối TLS tới `api.vieneu.io`.
2. **Bảo vệ chống `429 / 503` (Rate Limit 2 tầng của VieNeu)**:
   - Thêm **semaphore giới hạn đồng thời** (`max_concurrency`, mặc định linh hoạt theo config) để tránh burst gây `429` ở Edge Proxy.
   - Thêm **retry có kiểm soát** (tối đa 2 lần) khi gặp `429 / 502 / 503 / 504`, tôn trọng header `Retry-After` hoặc exponential backoff + jitter (tự dừng ngay nếu `ctx.Done()` do người dùng ngắt lời).
3. **Hỗ trợ Key Pool (tùy chọn mở rộng sau này)**:
   - Hỗ trợ `api_keys` (hoặc nhiều key cách nhau dấu phẩy) xoay vòng round-robin và tạm cooldown key vừa dính `429`.
4. **Giảm chi phí sàn 50 ký tự/request**:
   - Đảm bảo hỗ trợ chọn giọng linh hoạt (`voice` theo slug V4 như `nho-ngot-ngao`, `tuong-vy`, `dang-quan`...) và kiểm tra cơ chế tách đoạn TTS để hạn chế gửi các mảnh vụn dưới 50 ký tự.
5. **Unit tests**:
   - Bổ sung test trong `internal/domain/tts/openai/openai_test.go` cho: retry `429` có `Retry-After`, hủy giữa chừng theo `ctx`, giới hạn concurrency, và xoay vòng key.

---

## Giai đoạn 2 — Mở rộng tải ASR ChunkFormer & TEN-VAD (tận dụng 4 vCPU giải phóng)
1. **ChunkFormer (`deployment/vps/chunkformer_bridge.py` & `compose.chunkformer.yaml`)**:
   - Hỗ trợ đa worker (`CHUNKFORMER_WORKERS=2`, mỗi worker `CHUNKFORMER_THREADS=2`, mỗi worker giữ session ONNX riêng) thay vì `max_workers=1`.
   - Tăng `capacity` từ `4` → `12`, `max_connections` từ `16` → `32`, `cpus: 4`.
2. **TEN-VAD & Manager ASR Config**:
   - Tăng `ten_vad.pool_size` từ `4` → `16` (cả trong `main_config.yaml` và bảng `configs` Manager).
   - Tăng `asr` (`chunkformer_ctc_large_vie_int8`) `max_connections` từ `4` → `16`.

---

## Giai đoạn 3 — Script cấu hình & Rollout an toàn (có Rollback)
1. Tạo script `deployment/vps/configure_vieneu_cloud.py` (tương tự `configure_chunkformer.py`):
   - `prepare`: lưu snapshot TTS hiện tại, tạo config TTS mới `vieneu_cloud_v4` qua `/api/admin/configs` (lấy `VIENEU_CLOUD_API_KEY` từ file secret riêng trên VPS `/root/.config/xiaozhi-go/vieneu_cloud.env` quyền `0600`, không đưa key vào Git).
   - `activate`: chuyển mặc định sang `vieneu_cloud_v4` + smoke test gọi TTS thật + kiểm tra TLS/OTA/WSS.
   - `rollback`: trả về TTS cũ ngay nếu có sự cố.
2. **Test trên nhánh `feat/vieneu-cloud-tts-scale`**:
   - Chạy `go test ./internal/domain/tts/openai/...`, `go vet`, Python unit tests, và CI Linux.

---

## Giai đoạn 4 — Triển khai, Kiểm thử đa robot & Gỡ container VieNeu trên VPS
1. Merge `feat/vieneu-cloud-tts-scale` → `production` và deploy backend + ChunkFormer 2-worker qua GitHub Actions.
2. Kích hoạt `vieneu_cloud_v4` (khi bạn cung cấp API key `vn_sk_...` hoặc `vn_test_...` và giọng mặc định mong muốn).
3. **Nghiệm thu tải đồng thời**:
   - Test 1 robot thật (độ trễ đầu câu, chất lượng giọng V4, ngắt lời giữa chừng).
   - Chạy kiểm thử tải song song 4–8 luồng ASR + TTS đồng thời để đo p95 latency và kiểm tra `0` lỗi `429`.
4. **Dọn dẹp giảm tải VPS**:
   - Sau khi xác nhận chạy ổn định, dừng & xóa container `xiaozhi-go-tts-1`, xóa image `xiaozhi-vieneu-cpu:*` và gỡ service `tts` khỏi `compose.yaml` (sao lưu `compose.yaml.tts.bak`).
   - Kết quả kỳ vọng trên VPS: còn 3 container (`backend`, `asr-chunkformer`, `gateway`), tổng RAM dùng **< 1.2 GiB / 12 GiB**, gánh mượt **8 – 12 robot nói cùng lúc** / **40 – 80 robot dùng luân phiên**.
