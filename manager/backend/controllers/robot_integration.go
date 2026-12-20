package controllers

import (
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"xiaozhi/manager/backend/models"
)

// Never use device_code to look up a public label. Retain labels even after a device reset.
func robotIdentity(db *gorm.DB, d models.Device) (string, error) {
	mac, err := net.ParseMAC(d.DeviceName)
	if err != nil || len(mac) != 6 {
		return "", errors.New("invalid MAC")
	}
	key := mac.String()
	var row models.RobotIdentity
	q := db.Where("mac = ?", key).Limit(1).Find(&row)
	if q.Error != nil || q.RowsAffected == 1 {
		return row.Code, q.Error
	}
	for i := 0; i < 16; i++ {
		code := generateCode()
		if code == d.DeviceCode {
			continue
		}
		r := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.RobotIdentity{MAC: key, Code: code})
		if r.Error != nil {
			return "", r.Error
		}
		if r.RowsAffected == 1 {
			return code, nil
		}
		if err := db.Where("mac = ?", key).Limit(1).Find(&row).Error; err != nil {
			return "", err
		}
		if row.Code != "" {
			return row.Code, nil
		}
	}
	return "", errors.New("no robot code available")
}

func (dac *DeviceActivationController) RobotCode(c *gin.Context) {
	mac, err := net.ParseMAC(c.Query("device_id"))
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 {
		c.AbortWithStatus(400)
		return
	}
	var code string
	err = dac.DB.Transaction(func(tx *gorm.DB) error {
		var d models.Device
		q := tx.Where("lower(device_name) = ?", mac.String()).Limit(1).Find(&d)
		if q.Error != nil {
			return q.Error
		}
		if q.RowsAffected == 0 {
			d = models.Device{DeviceName: mac.String(), DeviceCode: generateCode(), Challenge: generateChallenge()}
			if e := tx.Create(&d).Error; e != nil {
				return e
			}
		}
		var e error
		code, e = robotIdentity(tx, d)
		return e
	})
	if err != nil {
		c.AbortWithStatus(503)
		return
	}
	c.JSON(200, gin.H{"robot_code": code})
}

// A separate server-side key maps to one non-admin account. No user JWT or internal token is accepted.
func RegisterIntegration(api *gin.RouterGroup, db *gorm.DB, preview gin.HandlerFunc) {
	ac := AdminController{DB: db}
	uc := UserController{DB: db}
	var mu sync.Mutex
	var window int64
	var requests int
	g := api.Group("/integration/v1", func(c *gin.Context) {
		key := os.Getenv("ZO_GO_API_KEY")
		uid, err := strconv.ParseUint(os.Getenv("ZO_GO_USER_ID"), 10, 32)
		if len(key) < 32 || err != nil || uid == 0 || subtle.ConstantTimeCompare([]byte(c.GetHeader("Authorization")), []byte("Bearer "+key)) != 1 {
			c.AbortWithStatus(401)
			return
		}
		mu.Lock()
		if now := time.Now().Unix() / 60; now != window {
			window = now
			requests = 0
		}
		requests++
		limited := requests > 600
		mu.Unlock()
		if limited {
			c.AbortWithStatus(429)
			return
		}
		var u models.User
		if db.Where("id = ? AND role = ?", uid, "user").First(&u).Error != nil {
			c.AbortWithStatus(403)
			return
		}
		c.Set("user_id", u.ID)
		c.Set("role", "user")
		c.Header("Cache-Control", "no-store")
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32768)
	})
	g.GET("/voices", ac.DeviceVoices)
	g.POST("/preview", preview)
	g.GET("/agents", uc.GetAgents)
	g.POST("/agents", uc.CreateAgent)
	g.GET("/agents/:id", uc.GetAgent)
	g.PUT("/agents/:id", uc.UpdateAgent)
	g.GET("/devices", func(c *gin.Context) {
		uid := c.GetUint("user_id")
		var ds []models.Device
		query := db.Where("role_id IS NULL OR role_id = 0")
		if code := c.Query("code"); code != "" {
			var label models.RobotIdentity
			if !isSixDigitCode(code) || db.Where("code = ?", code).First(&label).Error != nil {
				c.AbortWithStatus(404)
				return
			}
			query = query.Where("lower(device_name) = ? AND (user_id = ? OR (user_id = 0 AND agent_id = 0 AND activated = ?))", label.MAC, uid, false)
		} else {
			query = query.Where("user_id = ? AND activated = ?", uid, true)
		}
		if query.Find(&ds).Error != nil {
			c.AbortWithStatus(503)
			return
		}
		rows := []gin.H{}
		for _, d := range ds {
			code, err := robotIdentity(db, d)
			if err != nil {
				continue
			}
			rows = append(rows, gin.H{"id": d.ID, "user_id": d.UserID, "agent_id": d.AgentID, "activated": d.Activated, "device_name": d.DeviceName, "robot_code": code, "voice": d.ZeroOneVoice, "style": d.ZeroOneStyle, "last_active_at": d.LastActiveAt})
		}
		c.JSON(200, gin.H{"data": rows, "user_id": uid})
	})
	g.POST("/agents/:id/devices", func(c *gin.Context) {
		id, ok := parseUintParam(c, "id")
		if !ok {
			return
		}
		var req struct {
			Code     string `json:"robot_code"`
			MAC      string `json:"device_name"`
			Previous uint   `json:"previous_agent"`
			Nickname string `json:"nick_name"`
		}
		if c.ShouldBindJSON(&req) != nil || !isSixDigitCode(req.Code) {
			c.AbortWithStatus(400)
			return
		}
		uid := c.GetUint("user_id")
		err := db.Transaction(func(tx *gorm.DB) error {
			var a models.Agent
			if tx.Where("id = ? AND user_id = ?", id, uid).First(&a).Error != nil || !strings.HasPrefix(a.Name, "zo-") {
				return errors.New("invalid agent")
			}
			var label models.RobotIdentity
			if tx.Where("mac = ? AND code = ?", strings.ToLower(req.MAC), req.Code).First(&label).Error != nil {
				return errors.New("unknown label")
			}
			var count int64
			if tx.Model(&models.Device{}).Where("agent_id = ?", id).Count(&count).Error != nil || count != 0 {
				return errors.New("agent occupied")
			}
			r := tx.Model(&models.Device{}).Where("device_name = ? AND agent_id = ? AND (role_id IS NULL OR role_id = 0)", req.MAC, req.Previous).Where("(user_id = ? AND activated = ?) OR (user_id = 0 AND agent_id = 0 AND activated = ?)", uid, true, false).Updates(map[string]any{"activated": true, "user_id": uid, "agent_id": id, "nick_name": req.Nickname})
			if r.Error != nil || r.RowsAffected != 1 {
				return errors.New("device changed")
			}
			return nil
		})
		if err != nil {
			c.AbortWithStatus(409)
			return
		}
		c.JSON(200, gin.H{"success": true})
	})
	g.POST("/preferences", ac.SaveDevicePreference)
}
