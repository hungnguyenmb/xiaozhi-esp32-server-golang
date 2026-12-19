package controllers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"xiaozhi/manager/backend/models"
)

func TestDeviceVoiceDefault(t *testing.T) {
	for _, test := range []struct {
		explicit    bool
		saved, want string
	}{
		{false, "", "Hải Đăng"}, {true, "", "Adam"}, {true, "Trúc Ly", "Trúc Ly"},
	} {
		cfg := models.Config{Provider: "openai", JsonData: `{"model":"vieneu-v3-turbo","voice":"Adam"}`}
		applyDeviceVoice(&cfg, models.Device{ZeroOneVoice: test.saved}, test.explicit)
		var data map[string]any
		if json.Unmarshal([]byte(cfg.JsonData), &data) != nil || data["voice"] != test.want {
			t.Fatal(cfg.JsonData)
		}
	}
	cfg := models.Config{Provider: "openai", JsonData: `{"model":"vieneu-v4"}`}
	applyDeviceVoice(&cfg, models.Device{ZeroOneVoice: "Trúc Ly"}, false)
	if strings.Contains(cfg.JsonData, "voice") {
		t.Fatal(cfg.JsonData)
	}
}

func TestDeviceVoiceScope(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&models.Device{}, &models.Config{}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"voices":[{"id":"Trúc Ly","name":"Trúc Ly","gender":"female"},{"id":"private","cloned":true}]}`))
	}))
	defer srv.Close()
	cfg := models.Config{Type: "tts", ConfigID: "vieneu_tts", Provider: "openai", Enabled: true, JsonData: `{"model":"vieneu-v3-turbo","api_url":"` + srv.URL + `/vieneu/v1/audio/speech"}`}
	if err = db.Create(&cfg).Error; err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		if err = db.Create(&models.Device{DeviceName: name, DeviceCode: name, AgentID: 5, Activated: true}).Error; err != nil {
			t.Fatal(err)
		}
	}
	ac := AdminController{DB: db}
	v, err := ac.publicVoices()
	if err != nil || len(v) != 1 || v[0].Region != "Bắc" {
		t.Fatal(v, err)
	}
	for _, tc := range []struct {
		id, voice string
		code      int
	}{{"a", "private", 400}, {"bad", "Trúc Ly", 404}, {"a", "Trúc Ly", 200}} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(`{"device_id":"`+tc.id+`","agent_id":"5","kind":"voice","value":"`+tc.voice+`"}`))
		ac.SaveDevicePreference(c)
		if w.Code != tc.code {
			t.Fatalf("status %d expected %d", w.Code, tc.code)
		}
	}
	var devices []models.Device
	if err = db.Order("id").Find(&devices).Error; err != nil || len(devices) != 2 || devices[0].ZeroOneVoice != "Trúc Ly" || devices[1].ZeroOneVoice != "" {
		t.Fatal("device isolation", err)
	}
}
