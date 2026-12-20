package controllers

import (
	"encoding/json"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"xiaozhi/manager/backend/models"
)

func TestRobotIdentityAndScope(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.DB()
	conn.SetMaxOpenConns(1)
	defer conn.Close()
	if err := db.AutoMigrate(&models.RobotIdentity{}, &models.Device{}, &models.User{}); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("x", 40)
	t.Setenv("ZO_GO_API_KEY", key)
	t.Setenv("ZO_GO_USER_ID", "1")
	db.Create(&models.User{Username: "test", Role: "user"})
	r := gin.New()
	dac := DeviceActivationController{DB: db}
	r.POST("/internal", dac.RobotCode)
	RegisterIntegration(r.Group("/api"), db, func(*gin.Context) {})
	call := func(method, path, token, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s got %d want %d", path, w.Code, status)
		}
		return w.Body.String()
	}
	boot := func(mac string) string {
		var resp map[string]string
		if err := json.Unmarshal([]byte(call("POST", "/internal?device_id="+mac, "", "", 200)), &resp); err != nil {
			t.Fatal(err)
		}
		return resp["robot_code"]
	}
	const mac = "02:00:00:00:aa:01"
	code := boot(mac)
	if !regexp.MustCompile("^[0-9]{6}$").MatchString(code) || boot(strings.ToUpper(mac)) != code || boot("02:00:00:00:aa:02") == code {
		t.Fatal("unstable or duplicate code")
	}
	var d models.Device
	db.Where("device_name = ?", mac).First(&d)
	if d.Activated || d.DeviceCode == code {
		t.Fatal("activation must be independent")
	}
	path := "/api/integration/v1/devices?code=" + code
	call("GET", path, code, "", 401)
	body := call("GET", path, key, "", 200)
	if !strings.Contains(body, mac) || strings.Contains(body, "device_code") || strings.Contains(body, "challenge") {
		t.Fatal("unsafe lookup")
	}
	db.Model(&d).Updates(map[string]any{"activated": true, "user_id": 2, "agent_id": 9, "device_code": "567890"})
	if boot(mac) != code || strings.Contains(call("GET", path, key, "", 200), mac) {
		t.Fatal("scope or identity changed")
	}
	call("POST", "/api/integration/v1/preferences", key, `{"device_id":"02:00:00:00:aa:01","agent_id":"9","kind":"style","value":"hocsinh"}`, 404)
	call("POST", "/internal?device_id=invalid", "", "", 400)
}
