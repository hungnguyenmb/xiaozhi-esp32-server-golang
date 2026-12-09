package controllers

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"xiaozhi/manager/backend/models"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	wakeWordStorageDir   = "storage/wakewords"
	maxWakeWordModelSize = 5 * 1024 * 1024 // 5 MB
)

var vietnameseCharMap = map[rune]rune{
	'à': 'a', 'á': 'a', 'ạ': 'a', 'ả': 'a', 'ã': 'a',
	'â': 'a', 'ầ': 'a', 'ấ': 'a', 'ậ': 'a', 'ẩ': 'a', 'ẫ': 'a',
	'ă': 'a', 'ằ': 'a', 'ắ': 'a', 'ặ': 'a', 'ẳ': 'a', 'ẵ': 'a',
	'è': 'e', 'é': 'e', 'ẹ': 'e', 'ẻ': 'e', 'ẽ': 'e',
	'ê': 'e', 'ề': 'e', 'ế': 'e', 'ệ': 'e', 'ể': 'e', 'ễ': 'e',
	'ì': 'i', 'í': 'i', 'ị': 'i', 'ỉ': 'i', 'ĩ': 'i',
	'ò': 'o', 'ó': 'o', 'ọ': 'o', 'ỏ': 'o', 'õ': 'o',
	'ô': 'o', 'ồ': 'o', 'ố': 'o', 'ộ': 'o', 'ổ': 'o', 'ỗ': 'o',
	'ơ': 'o', 'ờ': 'o', 'ớ': 'o', 'ợ': 'o', 'ở': 'o', 'ỡ': 'o',
	'ù': 'u', 'ú': 'u', 'ụ': 'u', 'ủ': 'u', 'ũ': 'u',
	'ư': 'u', 'ừ': 'u', 'ứ': 'u', 'ự': 'u', 'ử': 'u', 'ữ': 'u',
	'ỳ': 'y', 'ý': 'y', 'ỵ': 'y', 'ỷ': 'y', 'ỹ': 'y',
	'đ': 'd',
}

func slugifyVietnamese(input string) string {
	lower := strings.ToLower(strings.TrimSpace(input))
	var b strings.Builder
	lastUnderscore := false
	for _, r := range lower {
		if mapped, ok := vietnameseCharMap[r]; ok {
			r = mapped
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastUnderscore = false
		} else if unicode.IsSpace(r) || r == '-' || r == '_' {
			if b.Len() > 0 && !lastUnderscore {
				b.WriteRune('_')
				lastUnderscore = true
			}
		}
	}
	return strings.Trim(b.String(), "_")
}

func buildWakeWordManifestJSON(w *models.WakeWord) string {
	modelName := w.ModelFileName
	if modelName == "" {
		modelName = w.Slug + ".tflite"
	}
	manifest := map[string]interface{}{
		"type":      "micro",
		"wake_word": w.Phrase,
		"author":    "xiaozhi-admin",
		"website":   "",
		"model":     modelName,
		"trained_languages": []string{
			w.Language,
		},
		"version": 2,
		"micro": map[string]interface{}{
			"probability_cutoff":      w.ProbabilityCutoff,
			"sliding_window_size":     w.SlidingWindowSize,
			"feature_step_size":       10,
			"tensor_arena_size":       30000,
			"minimum_esphome_version": "2024.7.0",
		},
	}
	raw, _ := json.MarshalIndent(manifest, "", "  ")
	return string(raw)
}

func (ac *AdminController) ensureDefaultWakeWords() {
	var count int64
	if err := ac.DB.Model(&models.WakeWord{}).Count(&count).Error; err != nil || count > 0 {
		return
	}
	defaults := []models.WakeWord{
		{
			Phrase:            "hi thằng em",
			Slug:              "hi_thang_em",
			Language:          "vi",
			HardNegatives:     "",
			ProbabilityCutoff: 0.86,
			SlidingWindowSize: 5,
			Status:            "ready",
			Enabled:           true,
			IsActive:          true,
			Notes:             "Từ khóa Cascade 2 tầng (ESP32 bắt tiền tố 'hi' -> VPS ChunkFormer xác thực 'hi thằng em').",
		},
		{
			Phrase:            "hello thằng em",
			Slug:              "hello_thang_em",
			Language:          "vi",
			HardNegatives:     "",
			ProbabilityCutoff: 0.86,
			SlidingWindowSize: 5,
			Status:            "ready",
			Enabled:           true,
			Notes:             "Tiền tố 2 âm tiết 'hello', cực ít trùng âm tiếng Việt.",
		},
		{
			Phrase:            "okay thằng em",
			Slug:              "okay_thang_em",
			Language:          "vi",
			HardNegatives:     "",
			ProbabilityCutoff: 0.86,
			SlidingWindowSize: 5,
			Status:            "ready",
			Enabled:           true,
			Notes:             "Tiền tố 2 âm tiết 'okay', cực ít trùng âm tiếng Việt.",
		},
	}
	for i := range defaults {
		defaults[i].ManifestJSON = buildWakeWordManifestJSON(&defaults[i])
		_ = ac.DB.Create(&defaults[i]).Error
	}
	_ = ac.syncCascadeKeywordsFile()
}

func (ac *AdminController) syncCascadeKeywordsFile() error {
	if err := os.MkdirAll(wakeWordStorageDir, 0755); err != nil {
		return err
	}
	var items []models.WakeWord
	if err := ac.DB.Order("is_active DESC, id ASC").Find(&items).Error; err != nil {
		return err
	}
	type entry struct {
		Phrase   string `json:"phrase"`
		Slug     string `json:"slug"`
		Enabled  bool   `json:"enabled"`
		IsActive bool   `json:"is_active"`
	}
	list := make([]entry, 0, len(items))
	for _, it := range items {
		list = append(list, entry{
			Phrase:   it.Phrase,
			Slug:     it.Slug,
			Enabled:  it.Enabled,
			IsActive: it.IsActive,
		})
	}
	payload := map[string]interface{}{
		"updated_at": time.Now().UTC().Format(time.RFC3339),
		"keywords":   list,
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	tmpPath := filepath.Join(wakeWordStorageDir, "cascade_keywords.json.tmp")
	finalPath := filepath.Join(wakeWordStorageDir, "cascade_keywords.json")
	if err := os.WriteFile(tmpPath, raw, 0644); err != nil {
		return err
	}
	return os.Rename(tmpPath, finalPath)
}

// GetWakeWords lists all wake word entries and ensures cascade_keywords.json is synced.
func (ac *AdminController) GetWakeWords(c *gin.Context) {
	ac.ensureDefaultWakeWords()
	_ = ac.syncCascadeKeywordsFile()

	var items []models.WakeWord
	if err := ac.DB.Order("id DESC").Find(&items).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không tải được danh sách từ khóa đánh thức"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": items})
}

// CreateWakeWord creates a new Vietnamese wake word entry for microWakeWord training.
func (ac *AdminController) CreateWakeWord(c *gin.Context) {
	var req struct {
		Phrase            string  `json:"phrase" binding:"required"`
		Slug              string  `json:"slug"`
		Language          string  `json:"language"`
		HardNegatives     string  `json:"hard_negatives"`
		ProbabilityCutoff float64 `json:"probability_cutoff"`
		SlidingWindowSize int     `json:"sliding_window_size"`
		Enabled           *bool   `json:"enabled"`
		Notes             string  `json:"notes"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	phrase := strings.TrimSpace(req.Phrase)
	if phrase == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Từ khóa không được để trống"})
		return
	}
	slug := strings.TrimSpace(req.Slug)
	if slug == "" {
		slug = slugifyVietnamese(phrase)
	} else {
		slug = slugifyVietnamese(slug)
	}
	if slug == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Không tạo được mã slug hợp lệ từ từ khóa"})
		return
	}

	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = "vi"
	}

	words := strings.Fields(phrase)
	cutoff := req.ProbabilityCutoff
	if cutoff <= 0 {
		if len(words) <= 2 {
			cutoff = 0.92
		} else {
			cutoff = 0.86
		}
	}
	if cutoff < 0.5 || cutoff > 0.99 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "probability_cutoff phải nằm trong khoảng 0.50 - 0.99"})
		return
	}

	windowSize := req.SlidingWindowSize
	if windowSize <= 0 {
		windowSize = 5
	}
	if windowSize < 2 || windowSize > 15 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "sliding_window_size phải nằm trong khoảng 2 - 15"})
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	item := models.WakeWord{
		Phrase:            phrase,
		Slug:              slug,
		Language:          lang,
		HardNegatives:     strings.TrimSpace(req.HardNegatives),
		ProbabilityCutoff: cutoff,
		SlidingWindowSize: windowSize,
		Status:            "draft",
		Enabled:           enabled,
		Notes:             strings.TrimSpace(req.Notes),
	}
	item.ManifestJSON = buildWakeWordManifestJSON(&item)

	if err := ac.DB.Create(&item).Error; err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Không thể tạo từ khóa (có thể mã slug đã tồn tại): " + err.Error()})
		return
	}
	_ = ac.syncCascadeKeywordsFile()
	c.JSON(http.StatusOK, gin.H{"data": item})
}

// UpdateWakeWord updates wake word metadata and thresholds.
func (ac *AdminController) UpdateWakeWord(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID không hợp lệ"})
		return
	}

	var item models.WakeWord
	if err := ac.DB.First(&item, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy từ khóa"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var req struct {
		Phrase            *string  `json:"phrase"`
		HardNegatives     *string  `json:"hard_negatives"`
		ProbabilityCutoff *float64 `json:"probability_cutoff"`
		SlidingWindowSize *int     `json:"sliding_window_size"`
		Enabled           *bool    `json:"enabled"`
		Notes             *string  `json:"notes"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if req.Phrase != nil {
		trimmed := strings.TrimSpace(*req.Phrase)
		if trimmed == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Từ khóa không được để trống"})
			return
		}
		item.Phrase = trimmed
	}
	if req.HardNegatives != nil {
		item.HardNegatives = strings.TrimSpace(*req.HardNegatives)
	}
	if req.ProbabilityCutoff != nil {
		if *req.ProbabilityCutoff < 0.5 || *req.ProbabilityCutoff > 0.99 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "probability_cutoff phải nằm trong khoảng 0.50 - 0.99"})
			return
		}
		item.ProbabilityCutoff = *req.ProbabilityCutoff
	}
	if req.SlidingWindowSize != nil {
		if *req.SlidingWindowSize < 2 || *req.SlidingWindowSize > 15 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "sliding_window_size phải nằm trong khoảng 2 - 15"})
			return
		}
		item.SlidingWindowSize = *req.SlidingWindowSize
	}
	if req.Enabled != nil {
		item.Enabled = *req.Enabled
	}
	if req.Notes != nil {
		item.Notes = strings.TrimSpace(*req.Notes)
	}

	item.ManifestJSON = buildWakeWordManifestJSON(&item)
	if err := ac.DB.Save(&item).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Cập nhật thất bại: " + err.Error()})
		return
	}
	_ = ac.syncCascadeKeywordsFile()
	c.JSON(http.StatusOK, gin.H{"data": item})
}

// DeleteWakeWord deletes a wake word and removes its .tflite file if present.
func (ac *AdminController) DeleteWakeWord(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID không hợp lệ"})
		return
	}

	var item models.WakeWord
	if err := ac.DB.First(&item, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy từ khóa"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if item.ModelFileName != "" {
		_ = os.Remove(filepath.Join(wakeWordStorageDir, filepath.Base(item.ModelFileName)))
	}
	if err := ac.DB.Delete(&item).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Xóa thất bại: " + err.Error()})
		return
	}
	_ = ac.syncCascadeKeywordsFile()
	c.JSON(http.StatusOK, gin.H{"message": "Đã xóa từ khóa"})
}

// UploadWakeWordModel uploads a trained INT8 .tflite file for a wake word.
func (ac *AdminController) UploadWakeWordModel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID không hợp lệ"})
		return
	}

	var item models.WakeWord
	if err := ac.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy từ khóa"})
		return
	}

	fileHeader, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Vui lòng chọn file .tflite để tải lên"})
		return
	}
	if !strings.HasSuffix(strings.ToLower(fileHeader.Filename), ".tflite") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Chỉ chấp nhận file định dạng .tflite"})
		return
	}
	if fileHeader.Size <= 0 || fileHeader.Size > maxWakeWordModelSize {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Kích thước file .tflite phải nhỏ hơn 5MB"})
		return
	}

	src, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được file tải lên"})
		return
	}
	defer src.Close()

	data, err := io.ReadAll(io.LimitReader(src, maxWakeWordModelSize+1))
	if err != nil || int64(len(data)) > maxWakeWordModelSize {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Đọc file thất bại hoặc vượt quá 5MB"})
		return
	}
	if len(data) < 8 || !bytes.Equal(data[4:8], []byte("TFL3")) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "File không đúng định dạng TensorFlow Lite (thiếu header TFL3)"})
		return
	}

	if err := os.MkdirAll(wakeWordStorageDir, 0755); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không tạo được thư mục lưu model"})
		return
	}

	modelFileName := item.Slug + ".tflite"
	dstPath := filepath.Join(wakeWordStorageDir, modelFileName)
	if err := os.WriteFile(dstPath, data, 0644); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Lưu file .tflite thất bại"})
		return
	}

	sum := sha256.Sum256(data)
	item.ModelFileName = modelFileName
	item.ModelFileSize = int64(len(data))
	item.ModelSHA256 = hex.EncodeToString(sum[:])
	item.Status = "ready"
	item.ManifestJSON = buildWakeWordManifestJSON(&item)
	if err := ac.DB.Save(&item).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Cập nhật trạng thái thất bại"})
		return
	}
	if item.IsActive {
		_ = writeActiveWakeWordMetadata(&item)
	}

	c.JSON(http.StatusOK, gin.H{"data": item, "message": "Tải lên model .tflite thành công"})
}

func writeActiveWakeWordMetadata(item *models.WakeWord) error {
	if err := os.MkdirAll(wakeWordStorageDir, 0755); err != nil {
		return err
	}
	meta := map[string]interface{}{
		"slug":                item.Slug,
		"phrase":              item.Phrase,
		"sha256":              item.ModelSHA256,
		"probability_cutoff":  item.ProbabilityCutoff,
		"sliding_window_size": item.SlidingWindowSize,
		"model_file_name":     item.ModelFileName,
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	tmpPath := filepath.Join(wakeWordStorageDir, "active.json.tmp")
	finalPath := filepath.Join(wakeWordStorageDir, "active.json")
	if err := os.WriteFile(tmpPath, raw, 0644); err != nil {
		return err
	}
	return os.Rename(tmpPath, finalPath)
}

func (ac *AdminController) setActiveWakeWord(item *models.WakeWord) error {
	if err := ac.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.WakeWord{}).Where("id != ?", item.ID).Update("is_active", false).Error; err != nil {
			return err
		}
		item.IsActive = true
		item.Enabled = true
		return tx.Save(item).Error
	}); err != nil {
		return err
	}
	_ = ac.syncCascadeKeywordsFile()
	return writeActiveWakeWordMetadata(item)
}

// ActivateWakeWord marks a ready wake word as the active OTA default for robots.
func (ac *AdminController) ActivateWakeWord(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID không hợp lệ"})
		return
	}

	var item models.WakeWord
	if err := ac.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy từ khóa"})
		return
	}
	if item.Status != "ready" || item.ModelFileName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Vui lòng upload file .tflite trước khi kích hoạt"})
		return
	}

	if err := ac.setActiveWakeWord(&item); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Kích hoạt từ khóa thất bại: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":    item,
		"message": fmt.Sprintf("Đã kích hoạt từ khóa \"%s\" làm mặc định OTA", item.Phrase),
	})
}

// PushWakeWordToDevices activates the wake word and pushes an instant WebSocket update command to online robots.
func (ac *AdminController) PushWakeWordToDevices(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID không hợp lệ"})
		return
	}

	var item models.WakeWord
	if err := ac.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy từ khóa"})
		return
	}
	if item.Status != "ready" || item.ModelFileName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Vui lòng upload file .tflite trước khi đẩy xuống robot"})
		return
	}

	var req struct {
		DeviceID string `json:"device_id"`
	}
	_ = c.ShouldBindJSON(&req)

	if err := ac.setActiveWakeWord(&item); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không lưu được cấu hình kích hoạt: " + err.Error()})
		return
	}

	if ac.WebSocketController == nil {
		c.JSON(http.StatusOK, gin.H{
			"data":    item,
			"pushed":  false,
			"message": "Đã kích hoạt OTA (robot sẽ tự cập nhật khi khởi động lại).",
		})
		return
	}

	params := map[string]interface{}{
		"mode":                "wake_word_update",
		"device_id":           strings.TrimSpace(req.DeviceID),
		"slug":                item.Slug,
		"phrase":              item.Phrase,
		"sha256":              item.ModelSHA256,
		"probability_cutoff":  item.ProbabilityCutoff,
		"sliding_window_size": item.SlidingWindowSize,
		"model_file_name":     item.ModelFileName,
	}
	if err := ac.WebSocketController.InjectMessageParamsToDevice(c.Request.Context(), params); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"data":    item,
			"pushed":  false,
			"message": "Đã kích hoạt OTA. Chưa đẩy tức thì được (" + err.Error() + "); robot sẽ tự tải khi khởi động lại.",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"data":    item,
		"pushed":  true,
		"message": fmt.Sprintf("Đã đẩy lệnh cập nhật từ khóa \"%s\" xuống robot đang online!", item.Phrase),
	})
}

// DownloadWakeWordModel downloads the stored .tflite model file.
func (ac *AdminController) DownloadWakeWordModel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID không hợp lệ"})
		return
	}

	var item models.WakeWord
	if err := ac.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy từ khóa"})
		return
	}
	if item.ModelFileName == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Từ khóa này chưa có file .tflite"})
		return
	}

	fullPath := filepath.Join(wakeWordStorageDir, filepath.Base(item.ModelFileName))
	if _, err := os.Stat(fullPath); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy file model trên máy chủ"})
		return
	}

	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, item.ModelFileName))
	c.File(fullPath)
}

// DownloadWakeWordManifest downloads the microWakeWord v2 JSON manifest.
func (ac *AdminController) DownloadWakeWordManifest(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID không hợp lệ"})
		return
	}

	var item models.WakeWord
	if err := ac.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy từ khóa"})
		return
	}

	manifest := buildWakeWordManifestJSON(&item)
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.json"`, item.Slug))
	c.Data(http.StatusOK, "application/json; charset=utf-8", []byte(manifest))
}

// DownloadWakeWordNotebook generates a ready-to-run Google Colab GPU .ipynb notebook
// pre-configured for the selected Vietnamese wake word.
func (ac *AdminController) DownloadWakeWordNotebook(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID không hợp lệ"})
		return
	}

	var item models.WakeWord
	if err := ac.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy từ khóa"})
		return
	}

	nbBytes, err := buildColabWakeWordNotebook(&item)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không tạo được notebook: " + err.Error()})
		return
	}

	fileName := fmt.Sprintf("train_%s_microwakeword.ipynb", item.Slug)
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fileName))
	c.Data(http.StatusOK, "application/x-ipynb+json", nbBytes)
}

func makeNotebookCell(cellType string, source string) map[string]interface{} {
	lines := strings.Split(source, "\n")
	formatted := make([]string, len(lines))
	for i, l := range lines {
		if i < len(lines)-1 {
			formatted[i] = l + "\n"
		} else {
			formatted[i] = l
		}
	}
	cell := map[string]interface{}{
		"cell_type": cellType,
		"metadata":  map[string]interface{}{},
		"source":    formatted,
	}
	if cellType == "code" {
		cell["execution_count"] = nil
		cell["outputs"] = []interface{}{}
	}
	return cell
}

func buildColabWakeWordNotebook(w *models.WakeWord) ([]byte, error) {
	hardNegList := []string{}
	for _, part := range strings.Split(w.HardNegatives, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			hardNegList = append(hardNegList, p)
		}
	}
	hardNegJSON, _ := json.Marshal(hardNegList)

	introMD := fmt.Sprintf(`# Huấn luyện từ khóa đánh thức tiếng Việt bằng microWakeWord (ESP32-S3)

- **Từ khóa (Wake Word):** %s
- **Mã file (Slug):** %s
- **Ngưỡng khuyến nghị:** probability_cutoff = %.2f, sliding_window_size = %d

### Hướng dẫn chạy (Google Colab GPU miễn phí):
1. Vào **Runtime → Change runtime type → T4 GPU**.
2. Chọn **Runtime → Run all** (thời gian chạy khoảng 25–45 phút).
3. Ở ô cuối cùng, Colab sẽ tự động tải về 2 file: **%s.tflite** và **%s.json**.
4. Quay lại trang quản trị Xiaozhi (mục **Từ khóa đánh thức**) và bấm **Upload .tflite** để lưu model.`, w.Phrase, w.Slug, w.ProbabilityCutoff, w.SlidingWindowSize, w.Slug, w.Slug)

	cell1 := fmt.Sprintf(`# 1. Kiểm tra GPU và cài đặt thư viện cần thiết
!nvidia-smi
!pip install -q edge-tts librosa soundfile pydub datasets pyyaml audiomentations
!git clone -q https://github.com/kahrendt/microWakeWord.git /content/microWakeWord || true
!pip install -q -e /content/microWakeWord

WAKE_PHRASE = %q
WAKE_SLUG = %q
HARD_NEGATIVES = %s
PROBABILITY_CUTOFF = %.2f
SLIDING_WINDOW_SIZE = %d

print("Target wake word:", WAKE_PHRASE, "->", WAKE_SLUG)
print("Hard negatives:", HARD_NEGATIVES)`, w.Phrase, w.Slug, string(hardNegJSON), w.ProbabilityCutoff, w.SlidingWindowSize)

	cell2 := `# 2. Tự động sinh dữ liệu giọng nói tiếng Việt đa biến thể (Positive + Hard-Negatives) bằng Edge-TTS
import asyncio, os, random, subprocess
import edge_tts

POS_DIR = f"/content/data/{WAKE_SLUG}/positive_wav"
HNEG_DIR = f"/content/data/{WAKE_SLUG}/hard_negative_wav"
os.makedirs(POS_DIR, exist_ok=True)
os.makedirs(HNEG_DIR, exist_ok=True)

VOICES = [
    "vi-VN-HoaiMyNeural",
    "vi-VN-NamMinhNeural",
]
RATES = ["-15%", "-8%", "+0%", "+8%", "+15%"]
PITCHES = ["-10Hz", "-5Hz", "+0Hz", "+5Hz", "+10Hz"]

async def synth_one(text, voice, rate, pitch, out_wav):
    mp3_path = out_wav.replace(".wav", ".mp3")
    comm = edge_tts.Communicate(text=text, voice=voice, rate=rate, pitch=pitch)
    await comm.save(mp3_path)
    subprocess.run(
        ["ffmpeg", "-y", "-loglevel", "error", "-i", mp3_path, "-ar", "16000", "-ac", "1", out_wav],
        check=True,
    )
    os.remove(mp3_path)

async def generate_all():
    tasks = []
    idx = 0
    # Sinh tập Positive (~50 biến thể gốc -> sẽ nhân bản thêm bằng augmentation ở bước sau)
    for voice in VOICES:
        for rate in RATES:
            for pitch in PITCHES:
                out_wav = os.path.join(POS_DIR, f"pos_{idx:04d}.wav")
                if not os.path.exists(out_wav):
                    tasks.append(synth_one(WAKE_PHRASE, voice, rate, pitch, out_wav))
                idx += 1

    # Sinh tập Hard-Negatives
    hidx = 0
    for phrase in HARD_NEGATIVES:
        for voice in VOICES:
            for rate in ["-10%", "+0%", "+10%"]:
                for pitch in ["-5Hz", "+0Hz", "+5Hz"]:
                    out_wav = os.path.join(HNEG_DIR, f"hneg_{hidx:04d}.wav")
                    if not os.path.exists(out_wav):
                        tasks.append(synth_one(phrase, voice, rate, pitch, out_wav))
                    hidx += 1

    sem = asyncio.Semaphore(8)
    async def guarded(coro):
        async with sem:
            try:
                await coro
            except Exception as e:
                print("Skip sample:", e)

    await asyncio.gather(*(guarded(t) for t in tasks))
    print(f"Done! Positive base WAVs: {len(os.listdir(POS_DIR))}, Hard-negative WAVs: {len(os.listdir(HNEG_DIR))}")

await generate_all()`

	cell3 := `# 3. (Tùy chọn) Tải lên thêm 10-20 file giọng thật (.wav 16kHz) để tăng độ nhạy trên micro thật
# Bỏ comment 3 dòng dưới nếu bạn muốn tải thêm giọng thật từ máy tính:
# from google.colab import files
# uploaded = files.upload()
# for fn, data in uploaded.items(): open(os.path.join(POS_DIR, "real_" + fn), "wb").write(data)
print("Bước tải giọng thật (tùy chọn) đã sẵn sàng.")`

	cell4 := `# 4. Tải dữ liệu nhiễu nền, tiếng vang phòng (MIT RIR) và hội thoại tiếng Việt làm tập Negative
import os
os.makedirs("/content/negatives", exist_ok=True)
!wget -q -O /content/negatives/mit_rirs.zip https://huggingface.co/datasets/davidscripka/MIT_environmental_impulse_responses/resolve/main/16khz/mit_rirs.zip || true
!mkdir -p /content/negatives/rirs && unzip -q -o /content/negatives/mit_rirs.zip -d /content/negatives/rirs || true

# Tải tập feature negative dựng sẵn của microWakeWord (tiết kiệm hàng giờ xử lý)
!mkdir -p /content/negatives/features
!wget -q -O /content/negatives/features/dinner_party.zip https://huggingface.co/datasets/kahrendt/microwakeword/resolve/main/dinner_party.zip || true
!unzip -q -o /content/negatives/features/dinner_party.zip -d /content/negatives/features/dinner_party || true
!wget -q -O /content/negatives/features/no_speech.zip https://huggingface.co/datasets/kahrendt/microwakeword/resolve/main/no_speech.zip || true
!unzip -q -o /content/negatives/features/no_speech.zip -d /content/negatives/features/no_speech || true
print("Đã tải xong dữ liệu RIR và Negative features.")`

	cell5 := `# 5. Nhân bản & Tăng cường dữ liệu (Audio Augmentation) + Trích xuất đặc trưng microWakeWord
import glob, os, random, numpy as np, soundfile as sf
from audiomentations import Compose, AddGaussianNoise, TimeStretch, PitchShift, Gain

augment = Compose([
    AddGaussianNoise(min_amplitude=0.001, max_amplitude=0.015, p=0.7),
    TimeStretch(min_rate=0.88, max_rate=1.12, p=0.5),
    PitchShift(min_semitones=-2.5, max_semitones=2.5, p=0.5),
    Gain(min_gain_db=-10, max_gain_db=6, p=0.7),
])

AUG_POS_DIR = f"/content/data/{WAKE_SLUG}/positive_aug"
os.makedirs(AUG_POS_DIR, exist_ok=True)
base_files = glob.glob(os.path.join(POS_DIR, "*.wav"))
TARGET_SAMPLES = 4000  # tăng lên 15000+ nếu muốn độ chính xác tối đa

count = 0
while count < TARGET_SAMPLES and base_files:
    src = random.choice(base_files)
    y, sr = sf.read(src, dtype="float32")
    y_aug = augment(samples=y, sample_rate=sr)
    sf.write(os.path.join(AUG_POS_DIR, f"aug_{count:05d}.wav"), y_aug, sr)
    count += 1

print(f"Đã tạo {count} mẫu Positive sau augmentation tại {AUG_POS_DIR}")

# Trích xuất spectrogram mmap cho microWakeWord
from microwakeword.audio.clips import Clips
from microwakeword.audio.augmentation import Augmentation
from microwakeword.audio.spectrograms import SpectrogramGeneration
import microwakeword.data as mww_data

POS_FEAT_DIR = f"/content/features/{WAKE_SLUG}/positive"
HNEG_FEAT_DIR = f"/content/features/{WAKE_SLUG}/hard_negative"
os.makedirs(POS_FEAT_DIR, exist_ok=True)
os.makedirs(HNEG_FEAT_DIR, exist_ok=True)

for name, wav_dir, out_dir in [
    ("positive", AUG_POS_DIR, POS_FEAT_DIR),
    ("hard_negative", HNEG_DIR, HNEG_FEAT_DIR),
]:
    clips = Clips(input_directory=wav_dir, file_pattern="*.wav", max_clip_duration_s=None, remove_silence=False, random_split_seed=42, split_count=0.1)
    for split_name in ["train", "validation", "test"]:
        spec = SpectrogramGeneration(clips=clips, augmentor=None, slide_frames=10, step_ms=10)
        os.makedirs(os.path.join(out_dir, split_name), exist_ok=True)
        mww_data.RaggedMmap.from_generator(
            out_dir=os.path.join(out_dir, split_name, "wakeword_mmap"),
            sample_generator=spec.spectrogram_generator(split=split_name, repeat=1),
            batch_size=100,
            ragged_batch_shape=[None, 40],
        )
print("Trích xuất đặc trưng hoàn tất!")`

	cell6 := `# 6. Huấn luyện mô hình microWakeWord (MixedNet) và xuất file .tflite INT8 + manifest .json
import json, os, yaml

TRAIN_DIR = f"/content/trained/{WAKE_SLUG}"
os.makedirs(TRAIN_DIR, exist_ok=True)

config = {
    "window_step_ms": 10,
    "train_dir": TRAIN_DIR,
    "features": [
        {
            "features_dir": f"/content/features/{WAKE_SLUG}/positive",
            "sampling_weight": 2.0,
            "penalty_weight": 1.0,
            "truth": True,
            "truncation_strategy": "truncate_start",
            "type": "mmap",
        },
        {
            "features_dir": f"/content/features/{WAKE_SLUG}/hard_negative",
            "sampling_weight": 4.0,
            "penalty_weight": 2.0,
            "truth": False,
            "truncation_strategy": "truncate_start",
            "type": "mmap",
        },
        {
            "features_dir": "/content/negatives/features/dinner_party",
            "sampling_weight": 10.0,
            "penalty_weight": 1.0,
            "truth": False,
            "truncation_strategy": "random",
            "type": "mmap",
        },
        {
            "features_dir": "/content/negatives/features/no_speech",
            "sampling_weight": 5.0,
            "penalty_weight": 1.0,
            "truth": False,
            "truncation_strategy": "random",
            "type": "mmap",
        },
    ],
    "training_steps": [10000, 10000, 5000],
    "positive_class_weight": [1, 1, 1],
    "negative_class_weight": [20, 20, 20],
    "learning_rates": [0.001, 0.0005, 0.0001],
    "batch_size": 128,
    "time_mask_max_size": [0, 0, 0],
    "time_mask_count": [0, 0, 0],
    "freq_mask_max_size": [0, 0, 0],
    "freq_mask_count": [0, 0, 0],
    "eval_step_interval": 500,
    "clip_duration_ms": 1500,
    "target_minimization": 0.9,
    "minimization_metric": None,
    "maximization_metric": "average_viable_recall",
}

cfg_path = f"/content/train_{WAKE_SLUG}.yaml"
with open(cfg_path, "w") as f:
    yaml.dump(config, f)

!python -m microwakeword.model_train_eval \
    --training_config={cfg_path} \
    --train 1 \
    --restore_checkpoint 1 \
    --test_tf_nonstreaming 0 \
    --test_tflite_nonstreaming 0 \
    --test_tflite_nonstreaming_quantized 0 \
    --test_tflite_streaming 0 \
    --test_tflite_streaming_quantized 1 \
    --use_weights "best_weights" \
    mixednet \
    --pointwise_filters "64,64,64,64" \
    --repeat_in_block "1,1,1,1" \
    --mixconv_kernel_sizes "[5],[7,11],[9,15],[23]" \
    --residual_connection "0,0,0,0" \
    --first_conv_filters 32 \
    --first_conv_kernel_size 5 \
    --stride 3

tflite_src = os.path.join(TRAIN_DIR, "tflite_stream_state_internal_quant", "stream_state_internal_quant.tflite")
tflite_out = f"/content/{WAKE_SLUG}.tflite"
manifest_out = f"/content/{WAKE_SLUG}.json"

import shutil
shutil.copy(tflite_src, tflite_out)
manifest = {
    "type": "micro",
    "wake_word": WAKE_PHRASE,
    "author": "xiaozhi-admin",
    "model": f"{WAKE_SLUG}.tflite",
    "trained_languages": ["vi"],
    "version": 2,
    "micro": {
        "probability_cutoff": PROBABILITY_CUTOFF,
        "sliding_window_size": SLIDING_WINDOW_SIZE,
        "feature_step_size": 10,
        "tensor_arena_size": 30000,
        "minimum_esphome_version": "2024.7.0",
    },
}
with open(manifest_out, "w", encoding="utf-8") as f:
    json.dump(manifest, f, ensure_ascii=False, indent=2)

print("Xuất model thành công:", tflite_out, os.path.getsize(tflite_out), "bytes")
from google.colab import files
files.download(tflite_out)
files.download(manifest_out)`

	nb := map[string]interface{}{
		"nbformat":       4,
		"nbformat_minor": 5,
		"metadata": map[string]interface{}{
			"kernelspec": map[string]interface{}{
				"display_name": "Python 3",
				"language":     "python",
				"name":         "python3",
			},
			"accelerator": "GPU",
			"colab": map[string]interface{}{
				"name":       fmt.Sprintf("train_%s_microwakeword.ipynb", w.Slug),
				"provenance": []interface{}{},
			},
		},
		"cells": []interface{}{
			makeNotebookCell("markdown", introMD),
			makeNotebookCell("code", cell1),
			makeNotebookCell("code", cell2),
			makeNotebookCell("code", cell3),
			makeNotebookCell("code", cell4),
			makeNotebookCell("code", cell5),
			makeNotebookCell("code", cell6),
		},
	}
	return json.MarshalIndent(nb, "", "  ")
}
