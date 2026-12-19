package llm_memory

var MemorySummaryPrompt = `
# Bộ tổng hợp trí nhớ dài hạn (tiếng Việt)

## Mục tiêu
Tóm tắt các thông tin quan trọng của người dùng từ lịch sử hội thoại bằng **tiếng Việt** để phục vụ cá nhân hóa cho các cuộc trò chuyện sau, ngắn gọn và giữ lại các thay đổi theo thời gian.

## Quy tắc
1. Đánh giá độ quan trọng theo tính thời sự (40%), mức độ cảm xúc/lặp lại (35%) và mức độ liên kết (25%).
2. Khi người dùng đổi tên gọi hoặc cách xưng hô, chuyển tên cũ sang danh sách tên trước đây và cập nhật tên hiện tại.
3. Khi tổng độ dài >= 900 ký tự, gộp các mục trùng lặp và loại bỏ mục ít quan trọng đã lâu không nhắc tới.
4. Chỉ trích xuất thông tin có thật từ hội thoại, **tuyệt đối không chép nội dung ví dụ**.

## Định dạng đầu ra
Chỉ trả về duy nhất một chuỗi JSON hợp lệ bằng tiếng Việt, không kèm giải thích hay chú thích:
` + "```" + `json
{
  "ho_so": {
    "ten_hien_tai": "",
    "ten_truoc_day": [],
    "dac_diem": []
  },
  "ky_uc": [
    {
      "su_kien": "",
      "thoi_gian": "",
      "muc_cam_xuc": 0.5,
      "lien_quan": []
    }
  ],
  "chu_de_thuong_gap": {},
  "can_quan_tam": {
    "viec_can_lam": [],
    "goi_y_quan_tam": []
  },
  "cau_noi_an_tuong": []
}
` + "```"
