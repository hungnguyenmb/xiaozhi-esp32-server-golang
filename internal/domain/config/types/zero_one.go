package types

import (
	"maps"
	"strings"
)

// ApplyZeroOneProfile only modifies a session copy. Never let the headset
// select a provider, API URL, free-form prompt or private voice clone.
func (c *UConfig) ApplyZeroOneProfile(profile string) bool {
	voice, style, ok := strings.Cut(profile, "|")
	if !ok || c.RealtimeEnabled || c.Tts.Provider != "openai" || c.Tts.Config["model"] != "vieneu-v3-turbo" {
		return false
	}
	switch voice {
	case "Adam bựa", "Thiện Minh", "Hải Đăng", "Thiền Tâm Đức", "Minh Đức", "Phạm Tuyên", "Xuân Vĩnh", "Thanh Bình", "Quốc Tuấn",
		"Thái Sơn", "Minh Triết", "Đức Trí", "Adam", "Quang Sơn", "Trúc Ly", "Mai Anh", "Ngọc Huyền", "Ngọc Linh",
		"Đoan Trang", "Quỳnh Anh", "Thùy Dung", "Thục Đoan", "Mỹ Duyên", "Kim Thanh", "Ngọc Trân":
	default:
		return false
	}
	var instruction string
	switch style {
	case "giacatluong":
		instruction = "Phong cách Gia Cát Lượng. Nói điềm đạm, nho nhã, phân tích ngắn gọn như quân sư hiến kế."
	case "hocsinh":
		instruction = "Phong cách Học sinh. Nói lễ phép, hồn nhiên, tò mò và dùng ví dụ gần gũi với trường lớp."
	default:
		return false
	}
	c.Tts.Config = maps.Clone(c.Tts.Config)
	c.Tts.Config["voice"] = voice
	c.SystemPrompt += "\n" + instruction
	return true
}
