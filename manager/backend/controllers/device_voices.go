package controllers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"xiaozhi/manager/backend/models"
)

func applyDeviceVoice(tts *models.Config, device models.Device, explicitVoice bool) {
	var data map[string]any
	if tts.Provider != "openai" || json.Unmarshal([]byte(tts.JsonData), &data) != nil || data["model"] != "vieneu-v3-turbo" {
		return
	}
	if device.ZeroOneVoice != "" {
		data["voice"] = device.ZeroOneVoice
	} else if !explicitVoice {
		data["voice"] = "Hải Đăng"
	}
	if device.ZeroOneStyle != "" {
		data["zero_one_style"] = device.ZeroOneStyle
	}
	if raw, err := json.Marshal(data); err == nil {
		tts.JsonData = string(raw)
	}
}

// Older workers omit the accent even though voices_v3_turbo.json specifies it.
// Never guess the region of a new voice.
func presetRegion(name string) string {
	switch name {
	case "Adam bựa", "Thiện Minh", "Hải Đăng", "Thiền Tâm Đức", "Minh Đức", "Phạm Tuyên", "Xuân Vĩnh", "Thanh Bình", "Quốc Tuấn",
		"Trúc Ly", "Mai Anh", "Ngọc Huyền", "Ngọc Linh", "Đoan Trang", "Quỳnh Anh":
		return "Bắc"
	case "Thái Sơn", "Minh Triết", "Đức Trí", "Adam", "Thùy Dung", "Thục Đoan", "Mỹ Duyên", "Kim Thanh":
		return "Nam"
	case "Quang Sơn", "Ngọc Trân":
		return "Trung"
	}
	return ""
}

func (ac *AdminController) publicVoices() ([]VoiceOption, error) {
	var cfg models.Config
	if err := ac.DB.Where("type = ? AND config_id = ? AND enabled = ?", "tts", "vieneu_tts", true).First(&cfg).Error; err != nil {
		return nil, err
	}
	var api struct {
		URL   string `json:"api_url"`
		Key   string `json:"api_key"`
		Model string `json:"model"`
	}
	if json.Unmarshal([]byte(cfg.JsonData), &api) != nil || api.Model != "vieneu-v3-turbo" || !isVieNeuAPIURL(api.URL) {
		return nil, errors.New("missing local VieNeu config")
	}
	voices, err := fetchVieNeuVoicesCached(api.URL, api.Key)
	if err != nil {
		return nil, err
	}
	var result []VoiceOption
	for _, v := range voices {
		if v.Cloned || len(v.Value) > 128 || len(v.Label) > 100 || strings.ContainsAny(v.Label, "\n\r<>") {
			continue
		}
		if v.Region == "" {
			v.Region = presetRegion(v.Label)
		}
		v.Description = ""
		result = append(result, v)
	}
	return result, nil
}

func (ac *AdminController) DeviceVoices(c *gin.Context) {
	voices, err := ac.publicVoices()
	if err != nil || len(voices) == 0 {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	c.JSON(http.StatusOK, gin.H{"voices": voices})
}

func (ac *AdminController) SaveDevicePreference(c *gin.Context) {
	var req struct {
		DeviceID string `json:"device_id"`
		AgentID  string `json:"agent_id"`
		Kind     string `json:"kind"`
		Value    string `json:"value"`
	}
	if c.ShouldBindJSON(&req) != nil || req.DeviceID == "" || req.Value == "" {
		c.AbortWithStatus(400)
		return
	}
	var column string
	switch req.Kind {
	case "voice":
		voices, err := ac.publicVoices()
		if err != nil {
			c.AbortWithStatus(503)
			return
		}
		for _, v := range voices {
			if v.Value == req.Value {
				column = "zero_one_voice"
				break
			}
		}
	case "style":
		if req.Value == "giacatluong" || req.Value == "hocsinh" {
			column = "zero_one_style"
		}
	}
	if column == "" {
		c.AbortWithStatus(400)
		return
	}
	var device models.Device
	if req.AgentID == "" {
		req.AgentID = "0"
	}
	query := ac.DB.Where("device_name = ? AND activated = ? AND agent_id = ?", req.DeviceID, true, req.AgentID)
	if uid := c.GetUint("user_id"); uid != 0 {
		query = query.Where("user_id = ? AND agent_id <> 0 AND (role_id IS NULL OR role_id = 0)", uid)
	}
	if err := query.First(&device).Error; err != nil {
		c.AbortWithStatus(404)
		return
	}
	write := ac.DB.Model(&models.Device{}).Where("id = ? AND user_id = ? AND agent_id = ? AND activated = ?", device.ID, device.UserID, device.AgentID, true).Update(column, req.Value)
	if write.Error != nil || write.RowsAffected != 1 {
		c.AbortWithStatus(409)
		return
	}
	c.JSON(200, gin.H{"saved": true})
}
