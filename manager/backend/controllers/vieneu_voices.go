package controllers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	vieneuVoicesCacheTTL   = 15 * time.Minute
	voicePreviewStorageDir = "storage/voice_previews"
)

type cachedVieNeuVoices struct {
	voices    []VoiceOption
	fetchedAt time.Time
}

var (
	vieneuVoicesMu    sync.RWMutex
	vieneuVoicesCache = map[string]cachedVieNeuVoices{}
)

func isVieNeuAPIURL(apiURL string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(apiURL)), "vieneu")
}

func deriveVieNeuVoicesURL(apiURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(apiURL), "/")
	if idx := strings.Index(strings.ToLower(trimmed), "/audio/speech"); idx > 0 {
		trimmed = trimmed[:idx]
	}
	return trimmed + "/voices?engine=v4"
}

func fetchVieNeuVoicesCached(apiURL, apiKey string) ([]VoiceOption, error) {
	voicesURL := deriveVieNeuVoicesURL(apiURL)
	if voicesURL == "" {
		return nil, fmt.Errorf("empty VieNeu voices URL")
	}

	vieneuVoicesMu.RLock()
	if entry, ok := vieneuVoicesCache[voicesURL]; ok && time.Since(entry.fetchedAt) < vieneuVoicesCacheTTL && len(entry.voices) > 0 {
		copied := append([]VoiceOption(nil), entry.voices...)
		vieneuVoicesMu.RUnlock()
		return copied, nil
	}
	vieneuVoicesMu.RUnlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, voicesURL, nil)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("VieNeu voices API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload struct {
		Voices []struct {
			Cloned      bool   `json:"cloned"`
			ID          string `json:"id"`
			Slug        string `json:"slug"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Gender      string `json:"gender"`
			Region      string `json:"region"`
		} `json:"voices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}

	result := make([]VoiceOption, 0, len(payload.Voices))
	seen := make(map[string]bool, len(payload.Voices))
	for _, v := range payload.Voices {
		id := strings.TrimSpace(v.ID)
		if id == "" {
			id = strings.TrimSpace(v.Slug)
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		label := strings.TrimSpace(v.Name)
		if label == "" {
			label = id
		}
		result = append(result, VoiceOption{
			Cloned:      v.Cloned,
			Value:       id,
			Label:       label,
			Gender:      strings.ToLower(strings.TrimSpace(v.Gender)),
			Region:      strings.ToLower(strings.TrimSpace(v.Region)),
			Description: strings.TrimSpace(v.Description),
		})
	}

	if len(result) > 0 {
		vieneuVoicesMu.Lock()
		vieneuVoicesCache[voicesURL] = cachedVieNeuVoices{
			voices:    append([]VoiceOption(nil), result...),
			fetchedAt: time.Now(),
		}
		vieneuVoicesMu.Unlock()
	}

	return result, nil
}

func sanitizeCacheFilename(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "voice"
	}
	if len(out) > 64 {
		return out[:64]
	}
	return out
}

func (tpc *TTSPreviewController) previewOpenAITTS(ctx context.Context, resolved TTSPreviewRequest) ([]byte, string, error) {
	if strings.TrimSpace(resolved.APIURL) == "" {
		return nil, "", fmt.Errorf("TTS api_url chưa được cấu hình")
	}
	if strings.TrimSpace(resolved.Voice) == "" {
		return nil, "", fmt.Errorf("Vui lòng chọn giọng đọc trước khi nghe thử")
	}

	text := strings.TrimSpace(resolved.Text)
	if text == "" {
		text = "Xin chào, đây là giọng nói của mình, rất vui được trò chuyện cùng bạn."
	}

	// Persistent lazy disk cache: 1st preview calls VieNeu/OpenAI TTS once, subsequent plays serve from disk in <5ms
	textHash := sha256.Sum256([]byte(resolved.Model + "|" + text))
	cacheName := fmt.Sprintf("%s_%s_%s.mp3",
		sanitizeCacheFilename(resolved.ConfigID),
		sanitizeCacheFilename(resolved.Voice),
		hex.EncodeToString(textHash[:6]),
	)
	cachePath := filepath.Join(voicePreviewStorageDir, cacheName)
	if cachedBytes, err := os.ReadFile(cachePath); err == nil && len(cachedBytes) > 256 {
		return cachedBytes, "audio/mpeg", nil
	}

	reqBodyMap := map[string]interface{}{
		"input":           text,
		"voice":           resolved.Voice,
		"response_format": "mp3",
	}
	if strings.TrimSpace(resolved.Model) != "" {
		reqBodyMap["model"] = strings.TrimSpace(resolved.Model)
	}
	bodyBytes, err := json.Marshal(reqBodyMap)
	if err != nil {
		return nil, "", err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, resolved.APIURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(resolved.APIKey) != "" {
		httpReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(resolved.APIKey))
	}

	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, "", fmt.Errorf("Gọi TTS preview thất bại: %w", err)
	}
	defer resp.Body.Close()

	audioBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, "", fmt.Errorf("Đọc dữ liệu âm thanh thất bại: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("TTS API trả về lỗi HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(audioBytes)))
	}

	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "audio/mpeg"
	}

	// Best-effort atomic write to persistent disk cache
	if len(audioBytes) > 256 {
		if err := os.MkdirAll(voicePreviewStorageDir, 0755); err == nil {
			tmpPath := cachePath + ".tmp"
			if err := os.WriteFile(tmpPath, audioBytes, 0644); err == nil {
				_ = os.Rename(tmpPath, cachePath)
			}
		}
	}

	return audioBytes, ct, nil
}
