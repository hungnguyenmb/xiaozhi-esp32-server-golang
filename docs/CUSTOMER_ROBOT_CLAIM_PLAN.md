# Xiaozhi Go • Trang khách hàng nhận robot bằng QR và mã bán hàng

Đề xuất cho nhánh production tại 15c38327. Chưa tạo bảng, tài khoản, tên miền hay thay đổi dịch vụ. Giả định khách có thể dùng giọng mặc định ngay sau khi cấu hình WiFi. Nhận quyền quản lý là bước riêng, không yêu cầu robot đang online. Quyền này chỉ điều khiển Zero One.

## 1. Hành trình khách hàng trên điện thoại

1. Nhân viên đăng ký MAC WiFi STA đọc từ máy, số serial, chọn cấu hình mặc định và kiểm tra kích hoạt. In QR dạng `https://<ten-mien>/r/<public_id>`. public_id ngẫu nhiên chỉ dùng tìm trang, không phải mật khẩu. Có thể dùng chung một QR vào /nhan-robot khi chưa in tem riêng. Không để MAC, mã bí mật hoặc thông tin cá nhân trong URL.
2. Khi bán, nhân viên phát mã nhận quyền riêng cho từng robot, ví dụ chuỗi ngẫu nhiên 16 ký tự dễ đọc chia 4 nhóm. In trong phiếu kín hoặc giao riêng, không in ngoài hộp. Mã khách hàng trên hóa đơn nếu tuần tự hoặc dùng cho nhiều robot chỉ là mã tra cứu. Không dùng làm mật khẩu. Có thể cấp lại sau khi kiểm tra đơn hàng và hủy mã cũ.
3. Khách quét QR, thấy tên sản phẩm và vài ký tự cuối serial. Đăng nhập hoặc đăng ký tài khoản khách, quay lại đúng trang và nhập mã một lần. Nếu dùng QR chung, tra cứu bằng mã bảo mật rồi xác nhận serial. Không yêu cầu khách nhập MAC, URL hay API key.
4. Sau xác nhận, mở “Robot của tôi”. Mỗi thẻ có tên, serial rút gọn, lần kết nối Zero One gần nhất và nút “Cá nhân hóa”. Lần sau quét QR chỉ cần phiên đăng nhập hợp lệ của chủ. Thiết bị mới trên điện thoại khác cần đăng nhập lại. Không dùng mã đã đổi để đăng nhập.
5. Trang “Cá nhân hóa” gồm tên robot, cách xưng hô, giọng và nghe thử, mẫu tính cách, độ dài trả lời, hướng dẫn riêng có giới hạn. Lưu từng robot, báo rõ “Đã lưu, áp dụng từ phiên Zero One tiếp theo” cho tới khi kiểm chứng đồng bộ nóng. Khách vẫn sửa được cấu hình khi robot đang dùng Xiaozhi.me. Không suy diễn mất kết nối Go đồng nghĩa đang dùng Xiaozhi.me.
6. Giai đoạn đầu, hướng dẫn đổi server bằng MCP hoặc trang WiFi. Website không thể tự đẩy lệnh sang robot đang ở Xiaozhi.me chỉ bằng kết nối hội thoại Go. Chưa cần kênh quản lý thường trực.

## 2. Thành phần hiện có cần tận dụng và giới hạn

- manager/backend/router/router.go có /api/login, /api/register và nhóm /api/user cho devices, agents, tts-configs. Kiểm tra cờ đăng ký trên bản triển khai trước khi mở bán. Ưu tiên cùng ứng dụng Vue 3, route khách hàng riêng, không đưa giao diện admin cho khách.
- manager/backend/models/models.go có Device.UserID, AgentID, RoleID, Activated, DeviceName và DeviceCode. DeviceCode là mã kích hoạt 6 số, tách khỏi mã nhận quyền. DeviceName là định danh thiết bị, chưa có uniqueIndex tại model. Dò MAC trùng và khác định dạng trước migration. Không tự gộp hoặc chuyển chủ thiết bị hiện hữu.
- manager/backend/controllers/device_activation.go kiểm tra kích hoạt qua device_name. MAC ổn định khi đổi WiFi nhưng không chứng minh quyền sở hữu. Quyền website tách khỏi xác thực phần cứng. Nếu cần chống giả mạo robot, lập hạng mục xác thực thiết bị riêng.
- manager/backend/controllers/agent_device_service.go, BindToAgent cho phép tìm bằng MAC hoặc mã 6 số. Máy chưa có chủ có thể được gán trực tiếp. Thiết bị thuộc tài khoản xưởng lại bị chặn khi chuyển cho khách theo đường thông thường. Cần luồng bán hàng riêng, kiểm soát cả API cũ trước khi in mã. Rà soát Create, Update, Delete, Bind, Unbind, activation và các đường dùng MAC, kể cả khi thiết bị chưa kích hoạt. Khách không được tự đổi MAC, owner, Agent ID hoặc nhập provider. Giữ quyền quản trị có kiểm toán.
- manager/backend/controllers/admin.go, GetDeviceConfigs có nhánh RoleID ưu tiên trước Agent. Khi cấp Agent riêng phải kiểm tra cấu hình hiệu lực, không để role dùng chung che mất giọng và prompt đã chọn. Không thay đổi role toàn hệ thống.
- manager/backend/controllers/user.go, GetTTSConfigs trả cấu hình đang bật. Chỉ trả danh sách giọng đã cấp quyền từ provider nội bộ cho khách. Helper vieneu_voices.go thêm ?engine=v4 vào URL. Router local được kiểm tra hiện trả danh sách worker từ /vieneu/v1/voices và không dùng query này. Kiểm tra danh sách thực, quyền giọng clone và đường phát sau khi lưu. Dùng audio mẫu tạo sẵn cho giọng công khai.
- manager/frontend/src/components/common/AgentForm.vue và composables/useAgentFormOptions.js là nguồn tham khảo cho lựa chọn giọng. Không gửi toàn bộ AgentPayload bằng form rút gọn vì Update ghi cả các trường vắng mặt. Kiểm soát provider và quyền ở API, kể cả khi khách gọi các route user cũ.

## 3. Lược đồ và giao dịch nhận quyền

Đề xuất bảng mới robot_claims có device_id duy nhất, public_id và serial duy nhất, trạng thái, phiên bản mã, mã băm có khóa phía server, issued_at, expires_at, claimed_at và claimed_by. Giữ nhật ký phát, hủy, nhận, chuyển chủ, không lưu mã rõ trong log, URL, analytics hay CSV xuất kho. Giới hạn số lần thử theo tài khoản, địa chỉ và robot, dùng thông báo lỗi chung. Tách trạng thái kích hoạt dịch vụ khỏi tồn kho, đã bán, đã nhận, đã thu hồi.

- Trước bán, dùng tài khoản xưởng riêng bị giới hạn và cấu hình mẫu sạch. Không cho khách nhận thiết bị đã thuộc chủ khác. Không biến mọi thiết bị user_id=0 thành hàng có thể nhận. Chỉ quản lý những máy đã đăng ký vào luồng bán hàng.
- Trong một transaction GORM, xác thực người đăng nhập và mã, kiểm tra khớp QR nếu có, trạng thái, hạn và chủ hiện tại. Cập nhật có điều kiện theo phiên bản và trạng thái, yêu cầu RowsAffected=1. Tạo Agent riêng thuộc khách từ mẫu sạch, gắn thiết bị bằng điều kiện chủ cũ và xử lý RoleID có chủ đích, ghi nhận mã đã dùng. Nếu bất kỳ bước nào lỗi, rollback cả giao dịch. Không thay đổi trạng thái kích hoạt ngoài chính sách bán hàng. Hai lần nhấn không sinh hai Agent.
- Không chuyển chat, audio, bộ nhớ, API token hay dữ liệu thử tại xưởng sang chủ mới. Rà soát truy vấn theo device_id, phiên, user_id và mốc bàn giao. Không xóa bản ghi hiện hữu. Khi đổi trả phải kiểm tra người bán hoặc chủ hiện tại, thu hồi quyền cũ, vô hiệu phiên truy cập liên quan, tách dữ liệu rồi phát mã mới. Reset WiFi không chuyển chủ.

## 4. API đề xuất

| Route mới | Quyền và tác dụng |
|---|---|
| POST /api/admin/robot-claims | Nhân viên được phân quyền phát hoặc cấp lại mã cho đúng máy. Trả mã rõ duy nhất lần phát. |
| GET /api/customer/robots | Danh sách robot do người đăng nhập sở hữu. |
| POST /api/customer/claims | Tài khoản khách gửi mã trong body và public_id nếu có. Kiểm tra đồng thời và nhận quyền. |
| GET /api/customer/robots/:id/settings | Kiểm tra owner rồi trả các trường được phép, mẫu tính cách, phiên bản và giọng hợp lệ. |
| PATCH /api/customer/robots/:id/settings | Kiểm tra owner, Agent riêng, phiên bản, giới hạn đầu vào, whitelist giọng và mẫu. Chỉ cập nhật trường có mặt. |

Tạo controller/service quản lý bán hàng riêng trong manager/backend, thêm route và migration theo cơ chế hiện tại. Phía manager/frontend thêm route /r/:publicId, /nhan-robot, /robot-cua-toi và /robot/:id. Tái sử dụng đăng nhập khi phù hợp. Không cấp ngầm quyền mở toàn bộ console cho tài khoản khách. Liên kết router Vue phải hỗ trợ mở QR trực tiếp và refresh. HTTPS, kiểm tra phiên và CSRF phù hợp cơ chế đăng nhập hiện có.

Mẫu nhân vật tạo prompt từ cấu hình có cấu trúc. Giữ hướng dẫn cử chỉ của Zero One và các ký hiệu cảm xúc cần thiết. Không để phong cách local và Agent cùng chèn chỉ dẫn xung đột. Lần đầu chỉ cung cấp lựa chọn đơn giản. Không thay đổi ASR, Alpha, GTCRN, router TTS hoặc gói trả phí.

## 5. Kiểm thử và triển khai

1. Kiểm thử bằng database tạm và hai tài khoản. Bao gồm mã sai, hết hạn, QR khác robot, dùng lại, nhận đồng thời, owner khác, lỗi giữa chừng, nhập MAC hoặc mã cũ, xóa thiết bị và gọi trực tiếp API cũ. Xác nhận không lộ cấu hình nội bộ hoặc lịch sử trước bán.
2. Thử một khách có hai robot, cùng giọng rồi đổi riêng một máy. Đối chiếu kết quả GetDeviceConfigs và giọng thật, kể cả khi đổi mạng, mất điện, chuyển sang Xiaozhi.me rồi quay lại. Kiểm tra robot chưa nhận quyền vẫn dùng được cấu hình mặc định theo chính sách.
3. Kiểm thử trên trình duyệt điện thoại, quét QR trước và sau đăng nhập, mất mạng khi bấm lưu, thu hồi và bán lại. Không gọi cloud để nghe thử mặc định.
4. Migration bổ sung, sao lưu và thử khôi phục trước phát hành. Bật thử với một máy mẫu, sau đó mới mở rộng qua GitHub Actions nhánh production khi được duyệt. Khi rollback phải giữ chặn đường nhận bằng MAC cho hàng đã cấp mã, không vô hiệu hóa quyền chủ hiện tại. Không triển khai từ tài liệu này.
