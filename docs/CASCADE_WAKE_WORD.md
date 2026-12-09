# Cascade Wake Word (2 Tầng: ESP32 Prefix Gate + VPS ChunkFormer)

Tài liệu kỹ thuật mô tả kiến trúc, cấu hình, API và quy trình vận hành hệ thống nhận diện từ khóa đánh thức tiếng Việt **2 tầng (Cascade Wake Word)** trên hệ thống `xiaozhi-server-go` + firmware `zero-one` (ESP32-S3).

---

## 1. Kiến trúc tổng quan

```text
[Micro INMP441 trên ESP32-S3 (trạng thái IDLE)]
   │
   ▼
[ESP-SR AFE: Khử DC + NSNet2 khử ồn + VADNet1 neural VAD + ngưỡng RMS >= 500]
   │
   ▼
[Tầng 1 Offline trên ESP32: MultiNet7_en (mn7_en)]
   │  Chỉ mở cổng khi:
   │   1. Robot đang ở trạng thái IDLE
   │   2. Phát hiện tiền tố "hi" / "hey" / "hello" / "okay"
   │   3. Tổng thời lượng câu ngắn (0.35s – 2.8s)
   ▼
[POST /xiaozhi/wake-check (16kHz 16-bit mono PCM, ~30–60 KB)]
   │
   ▼
[Tầng 2 trên VPS: xiaozhi-go-backend -> ChunkFormer local (asr:10096)]
   │  - Giới hạn tần suất: max 1 request / 800ms mỗi Device-Id
   │  - Giới hạn đồng thời: max 3 worker song song (không làm chậm ASR hội thoại)
   │  - Quyền riêng tư: giữ PCM 100% trong RAM, hủy ngay sau khi kiểm tra
   │  - Bộ khớp tiếng Việt thông minh (bỏ dấu + chuẩn hóa tiền tố "hai/hay/hi" -> "hi",
   │    "hê lô/hello" -> "hello", "ô kê/ok" -> "okay" + độ tương đồng >= 80%)
   ▼
{"detected": true, "wake_word": "hi thằng em", "transcript": "hai thằng em", "latency_ms": 220}
   │
   ▼
[ESP32 gọi OnWakeWordDetected -> Mở WebSocket -> Robot tỉnh dậy & chào theo prompt]
```

---

## 2. Cấu hình trên Backend & VPS

### 2.1. Mã nguồn liên quan
- Endpoint kiểm tra từ khóa: `internal/app/server/websocket/wake_check.go`
- Unit test bộ khớp tiếng Việt: `internal/app/server/websocket/wake_check_test.go`
- Đăng ký route HTTP: `internal/app/server/websocket/websocket_server.go` (`/xiaozhi/wake-check`)
- Đồng bộ danh sách từ khóa từ Admin DB -> JSON: `manager/backend/controllers/wake_words.go` (`syncCascadeKeywordsFile()`)
- Giao diện quản trị: `manager/frontend/src/views/admin/WakeWords.vue`

### 2.2. File đồng bộ tức thì (`storage/wakewords/cascade_keywords.json`)
Mỗi khi admin thêm / sửa / xóa / bật-tắt từ khóa trên trang quản trị (`/admin/wake-words`), `manager/backend` tự động ghi nguyên tử (atomic rename) danh sách từ khóa vào:

```text
storage/wakewords/cascade_keywords.json
```

`xiaozhi-go` WebSocket server tự động phát hiện thay đổi qua `mtime` của file và cập nhật cache trong RAM ngay lập tức (**có hiệu lực sau < 1 giây**, không cần restart container và không cần nạp lại robot).

### 2.3. Cấu hình Nginx Gateway trên VPS
Trong `/opt/docker/antigravity/xiaozhi-go/runtime/nginx.conf` (server block `otazeroone.hungnguyenaistem.online`), bắt buộc phải mở route:

```nginx
location = /xiaozhi/wake-check {
    proxy_pass http://backend:8989/xiaozhi/wake-check;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    client_max_body_size 256k;
}
```

Sau khi sửa `nginx.conf`, reload gateway:

```bash
docker exec xiaozhi-go-gateway-1 nginx -t && docker exec xiaozhi-go-gateway-1 nginx -s reload
```

---

## 3. Đặc tả API `POST /xiaozhi/wake-check`

- **URL**: `https://otazeroone.hungnguyenaistem.online/xiaozhi/wake-check`
- **Method**: `POST`
- **Headers**:
  - `Device-Id`: MAC address của robot (bắt buộc; nếu `auth.enable=true` sẽ kiểm tra thiết bị đã kích hoạt).
  - `Client-Id`: UUID của thiết bị.
  - `Content-Type`: `audio/pcm` (16kHz, 16-bit signed little-endian mono; cũng hỗ trợ `audio/wav` chuẩn 44-byte header).
  - `X-Wake-Prefix` *(tùy chọn)*: tiền tố Tầng 1 ESP32 phát hiện (`hi`, `hey`, `hello`, `okay`) phục vụ theo dõi log.
- **Body**: Raw PCM 16kHz 16-bit mono (tối thiểu `6400` bytes = 200ms, tối đa `160000` bytes = 5s).
- **Response (`200 OK`)**:

```json
{
  "detected": true,
  "wake_word": "hi thằng em",
  "transcript": "hai thằng em",
  "prefix_hint": "hi",
  "latency_ms": 215
}
```

### Test nhanh bằng `curl`
```bash
curl -X POST https://otazeroone.hungnguyenaistem.online/xiaozhi/wake-check \
  -H "Device-Id: 14:c1:9f:52:5d:7c" \
  -H "Content-Type: audio/wav" \
  -H "X-Wake-Prefix: hi" \
  --data-binary @test_hi_thang_em.wav
```

---

## 4. Hướng dẫn thêm từ khóa mới trên Trang Quản Trị

1. Đăng nhập trang quản trị: `https://adminzeroone.hungnguyenaistem.online/` -> mục **Từ khóa đánh thức** (`/admin/wake-words`).
2. Bấm **Thêm từ khóa mới**.
3. Nhập cụm từ khóa tiếng Việt **bắt buộc bắt đầu bằng một trong 4 tiền tố** mà Tầng 1 ESP32 đang lắng nghe:
   - `hi ...` (VD: `hi thằng em`, `hi trợ lý`, `hi bé na`)
   - `hey ...` (VD: `hey thằng em`)
   - `hello ...` (VD: `hello thằng em` — *khuyên dùng ở nơi ồn vì 2 âm tiết, cực ít trùng tiếng Việt*)
   - `okay ...` (VD: `okay thằng em` — *2 âm tiết, rất ổn định*)
4. Bật công tắc **Bật** -> trạng thái hiện **Hoạt động ngay (VPS)**. Có thể bật nhiều cụm từ cùng lúc.

---

## 5. Bảo vệ tài nguyên & Quy tắc tinh chỉnh

- **Chống spam VPS**:
  - ESP32 đã lọc qua 4 lớp (`NSNet2` + `VADNet1` + ngưỡng `rms >= 500` + `mn7_en` tiền tố + độ dài `< 2.8s`), nên môi trường bình thường gần như **0 request/phút** khi không gọi tên.
  - Backend giới hạn thêm `1 req / 800ms` mỗi thiết bị và tối đa `3` luồng ChunkFormer chạy song song (`wakeCheckMaxConcurrency`).
- **Quyền riêng tư**:
  - Toàn bộ âm thanh gửi tới `/xiaozhi/wake-check` chỉ tồn tại trong RAM trong thời gian suy luận (~200ms) và bị hủy ngay lập tức, tuyệt đối không lưu ra đĩa.
- **Hướng mở rộng khi > 50–100 robot**:
  - Tách riêng container `Sherpa-ONNX Zipformer VI` INT8 (chỉ tốn ~25–35ms/câu) cho `getWakeCheckASRClient()` để không dùng chung `ChunkFormer` với luồng hội thoại chính.
