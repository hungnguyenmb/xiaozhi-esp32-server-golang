package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	llm_common "xiaozhi-esp32-server-golang/internal/domain/llm/common"
	log "xiaozhi-esp32-server-golang/logger"
)

const (
	welcomeCacheTTL        = 2 * time.Hour
	welcomeCacheMaxEntries = 64
)

type welcomeCacheEntry struct {
	Text      string
	Frames    [][]byte
	CreatedAt time.Time
}

type welcomeAudioCache struct {
	mu      sync.RWMutex
	entries map[string]welcomeCacheEntry
}

var globalWelcomeCache = &welcomeAudioCache{
	entries: make(map[string]welcomeCacheEntry),
}

func (c *welcomeAudioCache) Get(key string) (welcomeCacheEntry, bool) {
	if key == "" {
		return welcomeCacheEntry{}, false
	}
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || len(entry.Frames) == 0 {
		return welcomeCacheEntry{}, false
	}
	if time.Since(entry.CreatedAt) > welcomeCacheTTL {
		c.mu.Lock()
		delete(c.entries, key)
		c.mu.Unlock()
		return welcomeCacheEntry{}, false
	}
	return entry, true
}

func (c *welcomeAudioCache) Set(key, text string, frames [][]byte) {
	if key == "" || len(frames) == 0 {
		return
	}
	copied := make([][]byte, len(frames))
	for i, f := range frames {
		buf := make([]byte, len(f))
		copy(buf, f)
		copied[i] = buf
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= welcomeCacheMaxEntries {
		// Evict expired or oldest entry
		var oldestKey string
		var oldestTime time.Time
		for k, v := range c.entries {
			if time.Since(v.CreatedAt) > welcomeCacheTTL {
				delete(c.entries, k)
				continue
			}
			if oldestKey == "" || v.CreatedAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.CreatedAt
			}
		}
		if len(c.entries) >= welcomeCacheMaxEntries && oldestKey != "" {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[key] = welcomeCacheEntry{
		Text:      text,
		Frames:    copied,
		CreatedAt: time.Now(),
	}
}

func (s *ChatSession) buildWelcomeCacheKey() string {
	if s == nil || s.clientState == nil {
		return ""
	}
	ttsCfgJSON, _ := json.Marshal(s.clientState.DeviceConfig.Tts.Config)
	spkCfgJSON, _ := json.Marshal(s.clientState.SpeakerTTSConfig)
	raw := fmt.Sprintf(
		"prompt=%s|devprompt=%s|provider=%s|tts=%s|spk=%s|sr=%d|ch=%d|fd=%d",
		strings.TrimSpace(s.clientState.SystemPrompt),
		strings.TrimSpace(s.clientState.DeviceConfig.SystemPrompt),
		s.clientState.DeviceConfig.Tts.Provider,
		string(ttsCfgJSON),
		string(spkCfgJSON),
		s.clientState.OutputAudioFormat.SampleRate,
		s.clientState.OutputAudioFormat.Channels,
		s.clientState.OutputAudioFormat.FrameDuration,
	)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// StreamCachedWelcome streams pre-synthesized Opus frames directly to the client
// with near-zero latency (<10ms).
func (t *TTSManager) StreamCachedWelcome(ctx context.Context, text string, frames [][]byte) error {
	if len(frames) == 0 {
		return nil
	}
	if err := t.EnqueueMediaSentenceStart(ctx, text, nil); err != nil {
		return err
	}
	for _, frame := range frames {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if err := t.EnqueueMediaFrame(ctx, frame, nil); err != nil {
			return err
		}
	}
	return t.EnqueueMediaSentenceEnd(ctx, text, nil, nil)
}

// StreamAndCaptureWelcome synthesizes TTS live while forwarding every Opus frame
// immediately AND capturing a copy for the welcome cache.
func (t *TTSManager) StreamAndCaptureWelcome(ctx context.Context, text string) ([][]byte, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	metricCycle := t.currentTtsMetricCycle()
	outputChan, releaseFunc, err := t.generateTtsOnly(ctx, metricCycle, llm_common.LLMResponseStruct{
		Text:    text,
		IsStart: true,
		IsEnd:   true,
	})
	if err != nil {
		return nil, err
	}
	if releaseFunc != nil {
		defer releaseFunc()
	}
	if outputChan == nil {
		return nil, nil
	}

	if err := t.EnqueueMediaSentenceStart(ctx, text, nil); err != nil {
		return nil, err
	}

	var captured [][]byte
	for {
		select {
		case <-ctx.Done():
			t.finishTtsMetricRequest(ctx, metricCycle, ctx.Err())
			return nil, ctx.Err()
		case frame, ok := <-outputChan:
			if !ok {
				t.finishTtsMetricRequest(ctx, metricCycle, nil)
				if err := t.EnqueueMediaSentenceEnd(ctx, text, nil, nil); err != nil {
					return nil, err
				}
				return captured, nil
			}
			if len(frame) == 0 {
				continue
			}
			frameCopy := make([]byte, len(frame))
			copy(frameCopy, frame)
			captured = append(captured, frameCopy)
			if err := t.EnqueueMediaFrame(ctx, frameCopy, nil); err != nil {
				t.finishTtsMetricRequest(ctx, metricCycle, err)
				return nil, err
			}
		}
	}
}

func (s *ChatSession) playWelcomeGreeting(ctx context.Context, fallbackGreeting string) {
	cacheKey := s.buildWelcomeCacheKey()
	if entry, ok := globalWelcomeCache.Get(cacheKey); ok {
		log.Infof("HandleWelcome cache hit: device=%s text=%q frames=%d", s.clientState.DeviceID, entry.Text, len(entry.Frames))
		s.ttsManager.EnqueueTtsStartWithReason(s.clientState.Ctx, "HandleWelcome cached")
		err := s.ttsManager.StreamCachedWelcome(ctx, entry.Text, entry.Frames)
		s.ttsManager.EnqueueTtsStopWithReason(s.clientState.Ctx, "HandleWelcome cached end")
		s.ttsManager.RequestTurnEnd(ctx, err)
		return
	}

	greetingText := fallbackGreeting
	if s.llmManager != nil {
		wakeInstruction := "[Hệ thống] Người dùng vừa gọi từ khóa đánh thức robot. Hãy đáp lại đúng 1 câu chào CỰC NGẮN (chỉ 3 đến 7 từ, ví dụ: 'Dạ anh gọi em ạ?' hoặc 'Em nghe đây anh ơi!') theo đúng cách xưng hô và lời chào (nếu có) trong hướng dẫn của bạn."
		greetingText = s.llmManager.GeneratePromptAwareShortText(ctx, wakeInstruction, fallbackGreeting)
	}

	if ctx.Err() != nil || s.clientState.Ctx.Err() != nil {
		s.completeWelcomePlaybackWait(false)
		return
	}

	s.ttsManager.EnqueueTtsStartWithReason(s.clientState.Ctx, "HandleWelcome")
	frames, err := s.ttsManager.StreamAndCaptureWelcome(ctx, greetingText)
	if err == nil && len(frames) > 0 && ctx.Err() == nil {
		globalWelcomeCache.Set(cacheKey, greetingText, frames)
		log.Infof("HandleWelcome cached new greeting: device=%s text=%q frames=%d", s.clientState.DeviceID, greetingText, len(frames))
	} else if err != nil && ctx.Err() == nil {
		// Fallback to standard TTS path if direct stream failed
		err = s.ttsManager.handleTextResponse(ctx, llm_common.LLMResponseStruct{Text: greetingText}, true)
	}
	s.ttsManager.EnqueueTtsStopWithReason(s.clientState.Ctx, "HandleWelcome natural end")
	s.ttsManager.RequestTurnEnd(ctx, err)
}
