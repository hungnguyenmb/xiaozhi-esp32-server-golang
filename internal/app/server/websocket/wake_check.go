package websocket

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"xiaozhi-esp32-server-golang/internal/domain/asr/funasr"
	user_config "xiaozhi-esp32-server-golang/internal/domain/config"
	log "xiaozhi-esp32-server-golang/logger"

	"github.com/spf13/viper"
)

const (
	wakeCheckMaxBodyBytes     = 160 * 1024 // ~5s @ 16kHz 16-bit mono PCM
	wakeCheckMinPCMBytes      = 6400       // ~200ms @ 16kHz 16-bit mono PCM
	wakeCheckRateLimitWindow  = 800 * time.Millisecond
	wakeCheckMaxConcurrency   = 3
	wakeCheckASRTimeout       = 5 * time.Second
	cascadeKeywordsFilePath   = "storage/wakewords/cascade_keywords.json"
)

type cascadeKeywordEntry struct {
	Phrase   string `json:"phrase"`
	Slug     string `json:"slug"`
	Enabled  bool   `json:"enabled"`
	IsActive bool   `json:"is_active"`
}

type cascadeKeywordsPayload struct {
	UpdatedAt string                `json:"updated_at"`
	Keywords  []cascadeKeywordEntry `json:"keywords"`
}

type wakeCheckResponse struct {
	Detected   bool   `json:"detected"`
	WakeWord   string `json:"wake_word,omitempty"`
	Transcript string `json:"transcript,omitempty"`
	PrefixHint string `json:"prefix_hint,omitempty"`
	LatencyMs  int64  `json:"latency_ms"`
	Reason     string `json:"reason,omitempty"`
}

var (
	wakeCheckSem        = make(chan struct{}, wakeCheckMaxConcurrency)
	wakeCheckRateMu     sync.Mutex
	wakeCheckLastSeen   = map[string]time.Time{}
	wakeCheckKeywordsMu sync.RWMutex
	wakeCheckModTime    time.Time
	wakeCheckCachedList []cascadeKeywordEntry

	wakeCheckASRMu     sync.Mutex
	wakeCheckASRClient *funasr.Funasr
)

var wakeViFoldMap = map[rune]rune{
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

func normalizeWakeText(input string) string {
	lower := strings.ToLower(strings.TrimSpace(input))
	var b strings.Builder
	prevSpace := true
	for _, r := range lower {
		if mapped, ok := wakeViFoldMap[r]; ok {
			r = mapped
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevSpace = false
		} else if unicode.IsSpace(r) || unicode.IsPunct(r) {
			if !prevSpace {
				b.WriteRune(' ')
				prevSpace = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// canonicalizeWakePrefix normalizes common Vietnamese ASR transcriptions of English prefixes
// ("hi" -> "hai"/"hay"/"ai", "hello" -> "he lo"/"helo", "okay" -> "o ke"/"ok").
func canonicalizeWakePrefix(norm string) string {
	fields := strings.Fields(norm)
	if len(fields) == 0 {
		return ""
	}
	if len(fields) >= 2 {
		two := fields[0] + " " + fields[1]
		switch two {
		case "he lo", "ha lo", "a lo":
			return strings.TrimSpace("hello " + strings.Join(fields[2:], " "))
		case "o ke", "o key":
			return strings.TrimSpace("okay " + strings.Join(fields[2:], " "))
		}
	}
	switch fields[0] {
	case "hi", "hai", "hay", "hey", "he", "ai":
		fields[0] = "hi"
	case "hello", "helo", "alo", "halo":
		fields[0] = "hello"
	case "okay", "ok", "oke":
		fields[0] = "okay"
	}
	return strings.Join(fields, " ")
}

// stripLeadingWakePrefix removes a leading prefix token ("hi", "hello", "okay") to compare the core name.
func stripLeadingWakePrefix(canon string) (prefix string, rest string) {
	fields := strings.Fields(canon)
	if len(fields) == 0 {
		return "", ""
	}
	switch fields[0] {
	case "hi", "hello", "okay":
		return fields[0], strings.Join(fields[1:], " ")
	default:
		return "", canon
	}
}

func levenshteinRunes(a, b []rune) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[lb]
}

func runeSimilarity(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	maxLen := len(ra)
	if len(rb) > maxLen {
		maxLen = len(rb)
	}
	if maxLen == 0 {
		return 0
	}
	dist := levenshteinRunes(ra, rb)
	return 1.0 - float64(dist)/float64(maxLen)
}

func matchCascadeWakeWord(transcript string, keywords []cascadeKeywordEntry) (bool, string) {
	normTx := normalizeWakeText(transcript)
	if normTx == "" {
		return false, ""
	}
	canonTx := canonicalizeWakePrefix(normTx)
	txWords := strings.Fields(canonTx)
	// Reject long conversational sentences (> 8 words)
	if len(txWords) > 8 {
		return false, ""
	}
	txPrefix, txBody := stripLeadingWakePrefix(canonTx)

	for _, kw := range keywords {
		if !kw.Enabled {
			continue
		}
		normKw := normalizeWakeText(kw.Phrase)
		if normKw == "" {
			continue
		}
		canonKw := canonicalizeWakePrefix(normKw)
		kwWords := strings.Fields(canonKw)
		kwPrefix, kwBody := stripLeadingWakePrefix(canonKw)

		// 1. Exact canonical match (e.g., "hai thang em" == "hi thang em")
		if canonTx == canonKw {
			return true, kw.Phrase
		}

		// 2. Prefix match at start of short utterance (e.g., "hi thang em oi")
		if len(txWords) <= len(kwWords)+2 && strings.HasPrefix(canonTx, canonKw+" ") {
			return true, kw.Phrase
		}

		// 3. Same prefix group (or both have any stage-1 prefix) + high similarity on core Vietnamese name
		if kwBody != "" && txBody != "" && (kwPrefix == "" || txPrefix != "") {
			if txBody == kwBody || (len(txWords) <= len(kwWords)+2 && strings.HasPrefix(txBody, kwBody+" ")) {
				return true, kw.Phrase
			}
			// Allow slight ASR phonetic variation on short Vietnamese names (>= 0.80 similarity)
			if len([]rune(kwBody)) >= 5 && len(txWords) <= len(kwWords)+1 && runeSimilarity(txBody, kwBody) >= 0.80 {
				return true, kw.Phrase
			}
		}

		// 4. Overall fuzzy match for full phrase (handles slight ASR drop/merge)
		if len([]rune(canonKw)) >= 6 && len(txWords) <= len(kwWords)+1 && runeSimilarity(canonTx, canonKw) >= 0.82 {
			return true, kw.Phrase
		}
	}
	return false, ""
}

func loadCascadeKeywordsCached() []cascadeKeywordEntry {
	fallback := []cascadeKeywordEntry{
		{Phrase: "hi thằng em", Slug: "hi_thang_em", Enabled: true, IsActive: true},
		{Phrase: "hello thằng em", Slug: "hello_thang_em", Enabled: true},
		{Phrase: "okay thằng em", Slug: "okay_thang_em", Enabled: true},
	}

	info, err := os.Stat(cascadeKeywordsFilePath)
	if err != nil {
		// Fall back to active.json if cascade_keywords.json does not exist yet
		if raw, err2 := os.ReadFile(filepath.Join("storage", "wakewords", "active.json")); err2 == nil {
			var meta struct {
				Phrase string `json:"phrase"`
				Slug   string `json:"slug"`
			}
			if json.Unmarshal(raw, &meta) == nil && strings.TrimSpace(meta.Phrase) != "" {
				return append(fallback, cascadeKeywordEntry{
					Phrase:   meta.Phrase,
					Slug:     meta.Slug,
					Enabled:  true,
					IsActive: true,
				})
			}
		}
		return fallback
	}

	wakeCheckKeywordsMu.RLock()
	if !wakeCheckModTime.IsZero() && info.ModTime().Equal(wakeCheckModTime) && len(wakeCheckCachedList) > 0 {
		copied := append([]cascadeKeywordEntry(nil), wakeCheckCachedList...)
		wakeCheckKeywordsMu.RUnlock()
		return copied
	}
	wakeCheckKeywordsMu.RUnlock()

	raw, err := os.ReadFile(cascadeKeywordsFilePath)
	if err != nil {
		return fallback
	}
	var payload cascadeKeywordsPayload
	if err := json.Unmarshal(raw, &payload); err != nil || len(payload.Keywords) == 0 {
		return fallback
	}

	wakeCheckKeywordsMu.Lock()
	wakeCheckCachedList = payload.Keywords
	wakeCheckModTime = info.ModTime()
	copied := append([]cascadeKeywordEntry(nil), wakeCheckCachedList...)
	wakeCheckKeywordsMu.Unlock()
	return copied
}

func getWakeCheckASRClient() (*funasr.Funasr, error) {
	wakeCheckASRMu.Lock()
	defer wakeCheckASRMu.Unlock()
	if wakeCheckASRClient != nil {
		return wakeCheckASRClient, nil
	}
	host := strings.TrimSpace(viper.GetString("asr.funasr.host"))
	if host == "" {
		host = "asr"
	}
	port := strings.TrimSpace(viper.GetString("asr.funasr.port"))
	if port == "" {
		port = "10096"
	}
	mode := strings.TrimSpace(viper.GetString("asr.funasr.mode"))
	if mode == "" {
		mode = "offline"
	}
	client, err := funasr.NewFunasr(funasr.FunasrConfig{
		Host:          host,
		Port:          port,
		Mode:          mode,
		SampleRate:    16000,
		ChunkSize:     []int{5, 10, 5},
		ChunkInterval: 10,
		Timeout:       5,
	})
	if err != nil {
		return nil, err
	}
	wakeCheckASRClient = client
	return wakeCheckASRClient, nil
}

func ulawByteToInt16(u byte) int16 {
	u = ^u
	sign := u & 0x80
	exponent := (u >> 4) & 0x07
	mantissa := u & 0x0F
	sample := (int16(mantissa) << 3) + 0x84
	sample <<= exponent
	sample -= 0x84
	if sign != 0 {
		return -sample
	}
	return sample
}

func pcm16BytesToFloat32(pcmBytes []byte, contentType string) []float32 {
	if strings.Contains(strings.ToLower(contentType), "mulaw") {
		out := make([]float32, len(pcmBytes))
		for i, b := range pcmBytes {
			out[i] = float32(ulawByteToInt16(b)) / 32768.0
		}
		return out
	}
	// Strip standard 44-byte RIFF WAV header if provided
	if len(pcmBytes) > 44 && string(pcmBytes[0:4]) == "RIFF" && string(pcmBytes[8:12]) == "WAVE" {
		pcmBytes = pcmBytes[44:]
	}
	numSamples := len(pcmBytes) / 2
	out := make([]float32, numSamples)
	for i := 0; i < numSamples; i++ {
		sample := int16(binary.LittleEndian.Uint16(pcmBytes[2*i : 2*i+2]))
		out[i] = float32(sample) / 32768.0
	}
	return out
}

func allowWakeCheckRateLimit(deviceID string) bool {
	now := time.Now()
	wakeCheckRateMu.Lock()
	defer wakeCheckRateMu.Unlock()
	if last, ok := wakeCheckLastSeen[deviceID]; ok && now.Sub(last) < wakeCheckRateLimitWindow {
		return false
	}
	wakeCheckLastSeen[deviceID] = now
	if len(wakeCheckLastSeen) > 2048 {
		cutoff := now.Add(-5 * time.Minute)
		for k, v := range wakeCheckLastSeen {
			if v.Before(cutoff) {
				delete(wakeCheckLastSeen, k)
			}
		}
	}
	return true
}

// handleWakeCheck verifies Stage-1 ESP32 prefix utterances against configured Vietnamese wake words
// using the local ChunkFormer/FunASR service. Audio is kept strictly in RAM and discarded immediately.
func (s *WebSocketServer) handleWakeCheck(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodPost {
		http.Error(w, `{"detected":false,"reason":"method_not_allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	deviceID := strings.TrimSpace(r.Header.Get("Device-Id"))
	clientID := strings.TrimSpace(r.Header.Get("Client-Id"))
	prefixHint := strings.TrimSpace(r.Header.Get("X-Wake-Prefix"))
	if deviceID == "" {
		http.Error(w, `{"detected":false,"reason":"missing_device_id"}`, http.StatusBadRequest)
		return
	}

	if viper.GetBool("auth.enable") {
		if configProvider, err := user_config.GetProvider(viper.GetString("config_provider.type")); err == nil {
			activated, err := configProvider.IsDeviceActivated(r.Context(), deviceID, clientID)
			if err != nil || !activated {
				http.Error(w, `{"detected":false,"reason":"device_not_activated"}`, http.StatusForbidden)
				return
			}
		}
	}

	if !allowWakeCheckRateLimit(deviceID) {
		_ = json.NewEncoder(w).Encode(wakeCheckResponse{
			Detected:  false,
			Reason:    "rate_limited",
			LatencyMs: time.Since(started).Milliseconds(),
		})
		return
	}

	contentType := r.Header.Get("Content-Type")
	minBytes := wakeCheckMinPCMBytes
	if strings.Contains(strings.ToLower(contentType), "mulaw") {
		minBytes = wakeCheckMinPCMBytes / 2
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, wakeCheckMaxBodyBytes+1))
	if err != nil || len(body) < minBytes || len(body) > wakeCheckMaxBodyBytes {
		_ = json.NewEncoder(w).Encode(wakeCheckResponse{
			Detected:  false,
			Reason:    "invalid_audio_length",
			LatencyMs: time.Since(started).Milliseconds(),
		})
		return
	}

	// Non-blocking concurrency guard so wake-check never starves active chat ASR
	select {
	case wakeCheckSem <- struct{}{}:
		defer func() { <-wakeCheckSem }()
	default:
		_ = json.NewEncoder(w).Encode(wakeCheckResponse{
			Detected:  false,
			Reason:    "server_busy",
			LatencyMs: time.Since(started).Milliseconds(),
		})
		return
	}

	asrClient, err := getWakeCheckASRClient()
	if err != nil {
		log.Errorf("wake-check ASR init failed: %v", err)
		_ = json.NewEncoder(w).Encode(wakeCheckResponse{
			Detected:  false,
			Reason:    "asr_unavailable",
			LatencyMs: time.Since(started).Milliseconds(),
		})
		return
	}

	pcmFloat := pcm16BytesToFloat32(body, contentType)
	transcript, err := asrClient.Process(pcmFloat)
	if err != nil {
		// Retry once on stale idle FunASR WebSocket (e.g. broken pipe / EOF)
		log.Warnf("wake-check ASR first attempt failed, retrying once: device=%s err=%v", deviceID, err)
		transcript, err = asrClient.Process(pcmFloat)
	}
	if err != nil {
		log.Warnf("wake-check ASR error device=%s prefix=%s bytes=%d err=%v", deviceID, prefixHint, len(body), err)
		_ = json.NewEncoder(w).Encode(wakeCheckResponse{
			Detected:  false,
			Reason:    "asr_error",
			LatencyMs: time.Since(started).Milliseconds(),
		})
		return
	}

	keywords := loadCascadeKeywordsCached()
	matched, phrase := matchCascadeWakeWord(transcript, keywords)
	latencyMs := time.Since(started).Milliseconds()

	log.Infof("wake-check device=%s prefix=%s bytes=%d latency=%dms transcript=%q detected=%v matched=%q",
		deviceID, prefixHint, len(body), latencyMs, transcript, matched, phrase)

	_ = json.NewEncoder(w).Encode(wakeCheckResponse{
		Detected:   matched,
		WakeWord:   phrase,
		Transcript: transcript,
		PrefixHint: prefixHint,
		LatencyMs:  latencyMs,
	})
}
