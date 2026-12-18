package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopxl/beep"

	"xiaozhi-esp32-server-golang/internal/data/audio"
	"xiaozhi-esp32-server-golang/internal/util"
	log "xiaozhi-esp32-server-golang/logger"
)

const (
	defaultMaxConcurrency = 24
	defaultMaxRetries     = 2
	defaultRetryBaseMs    = 300
	maxRetryDelay         = 5 * time.Second
)

// 全局HTTP客户端，实现高并发连接池
var (
	httpClient     *http.Client
	httpClientOnce sync.Once

	hostLimitersMu sync.Mutex
	hostLimiters   = make(map[string]chan struct{})
)

// 获取配置了连接池的HTTP客户端
func getHTTPClient() *http.Client {
	httpClientOnce.Do(func() {
		transport := &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          200,
			MaxIdleConnsPerHost:   64,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
		httpClient = &http.Client{
			Transport: transport,
			Timeout:   60 * time.Second, // OpenAI / VieNeu TTS 可能需要更长时间
		}
	})
	return httpClient
}

func getHostLimiter(rawURL string, limit int) chan struct{} {
	if limit <= 0 {
		return nil
	}
	host := rawURL
	if parsed, err := url.Parse(rawURL); err == nil && parsed.Host != "" {
		host = parsed.Host
	}
	key := fmt.Sprintf("%s#%d", host, limit)
	hostLimitersMu.Lock()
	defer hostLimitersMu.Unlock()
	sem, ok := hostLimiters[key]
	if !ok {
		sem = make(chan struct{}, limit)
		hostLimiters[key] = sem
	}
	return sem
}

type apiKeyPool struct {
	keys     []string
	cooldown []int64 // unix nano until which key is cooled down
	counter  uint64
}

func newAPIKeyPool(keys []string) *apiKeyPool {
	cleaned := make([]string, 0, len(keys))
	seen := make(map[string]struct{}, len(keys))
	for _, raw := range keys {
		for _, part := range strings.Split(raw, ",") {
			k := strings.TrimSpace(part)
			if k == "" {
				continue
			}
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			cleaned = append(cleaned, k)
		}
	}
	return &apiKeyPool{
		keys:     cleaned,
		cooldown: make([]int64, len(cleaned)),
	}
}

func (kp *apiKeyPool) next() (string, int) {
	if kp == nil || len(kp.keys) == 0 {
		return "", -1
	}
	if len(kp.keys) == 1 {
		return kp.keys[0], 0
	}
	n := uint64(len(kp.keys))
	start := atomic.AddUint64(&kp.counter, 1) - 1
	now := time.Now().UnixNano()
	for i := uint64(0); i < n; i++ {
		idx := int((start + i) % n)
		if atomic.LoadInt64(&kp.cooldown[idx]) <= now {
			return kp.keys[idx], idx
		}
	}
	idx := int(start % n)
	return kp.keys[idx], idx
}

func (kp *apiKeyPool) markRateLimited(idx int, d time.Duration) {
	if kp == nil || idx < 0 || idx >= len(kp.cooldown) {
		return
	}
	if d <= 0 {
		d = 5 * time.Second
	}
	atomic.StoreInt64(&kp.cooldown[idx], time.Now().Add(d).UnixNano())
}

// OpenAITTSProvider OpenAI / VieNeu-compatible TTS提供者
type OpenAITTSProvider struct {
	APIKey         string
	APIURL         string
	Model          string
	Voice          string
	ResponseFormat string
	Speed          float64
	Stream         bool
	FrameDuration  int
	MaxConcurrency int
	MaxRetries     int
	RetryBaseDelay time.Duration
	keyPool        *apiKeyPool
}

// 请求结构体
type openAIRequest struct {
	Model          string  `json:"model"`
	Input          string  `json:"input"`
	Voice          string  `json:"voice"`
	ResponseFormat string  `json:"response_format,omitempty"`
	Speed          float64 `json:"speed,omitempty"`
	Stream         bool    `json:"stream,omitempty"`
}

func intConfigValue(config map[string]interface{}, key string, fallback int) int {
	v, ok := config[key]
	if !ok || v == nil {
		return fallback
	}
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return parsed
		}
	}
	return fallback
}

// NewOpenAITTSProvider 创建新的OpenAI TTS提供者
func NewOpenAITTSProvider(config map[string]interface{}) *OpenAITTSProvider {
	apiKey, _ := config["api_key"].(string)
	apiURL, _ := config["api_url"].(string)
	model, _ := config["model"].(string)
	voice, _ := config["voice"].(string)
	responseFormat, _ := config["response_format"].(string)
	speed, _ := config["speed"].(float64)
	stream, _ := config["stream"].(bool)
	frameDuration, _ := config["frame_duration"].(float64)

	rawKeys := []string{apiKey}
	switch extra := config["api_keys"].(type) {
	case []string:
		rawKeys = append(rawKeys, extra...)
	case []interface{}:
		for _, item := range extra {
			if s, ok := item.(string); ok {
				rawKeys = append(rawKeys, s)
			}
		}
	case string:
		rawKeys = append(rawKeys, extra)
	}
	pool := newAPIKeyPool(rawKeys)

	maxConcurrency := intConfigValue(config, "max_concurrency", defaultMaxConcurrency)
	maxRetries := intConfigValue(config, "max_retries", defaultMaxRetries)
	if maxRetries < 0 {
		maxRetries = 0
	}
	retryBaseMs := intConfigValue(config, "retry_base_delay_ms", defaultRetryBaseMs)
	if retryBaseMs <= 0 {
		retryBaseMs = defaultRetryBaseMs
	}

	// 设置默认值
	if apiURL == "" {
		apiURL = "https://api.openai.com/v1/audio/speech"
	}
	if model == "" {
		model = "tts-1" // tts-1 或 tts-1-hd
	}
	if voice == "" {
		voice = "alloy" // alloy, echo, fable, onyx, nova, shimmer
	}
	if responseFormat == "" {
		responseFormat = "mp3" // mp3, opus, aac, flac, wav, pcm
	}
	if speed == 0 {
		speed = 1.0 // 0.25 到 4.0
	}
	if frameDuration == 0 {
		frameDuration = audio.FrameDuration
	}

	return &OpenAITTSProvider{
		APIKey:         apiKey,
		APIURL:         apiURL,
		Model:          model,
		Voice:          voice,
		ResponseFormat: responseFormat,
		Stream:         stream,
		Speed:          speed,
		FrameDuration:  int(frameDuration),
		MaxConcurrency: maxConcurrency,
		MaxRetries:     maxRetries,
		RetryBaseDelay: time.Duration(retryBaseMs) * time.Millisecond,
		keyPool:        pool,
	}
}

func isRetryableStatus(code int) bool {
	return code == http.StatusTooManyRequests ||
		code == http.StatusBadGateway ||
		code == http.StatusServiceUnavailable ||
		code == http.StatusGatewayTimeout
}

func parseRetryDelay(resp *http.Response, attempt int, base time.Duration) time.Duration {
	if resp != nil {
		if raw := strings.TrimSpace(resp.Header.Get("Retry-After")); raw != "" {
			if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
				d := time.Duration(secs) * time.Second
				if d > maxRetryDelay {
					return maxRetryDelay
				}
				return d
			}
		}
	}
	if base <= 0 {
		base = time.Duration(defaultRetryBaseMs) * time.Millisecond
	}
	d := base << uint(attempt)
	jitter := time.Duration(rand.Int63n(int64(base/2) + 1))
	d += jitter
	if d > maxRetryDelay {
		return maxRetryDelay
	}
	return d
}

func (p *OpenAITTSProvider) doRequestWithRetry(ctx context.Context, jsonData []byte) (*http.Response, func(), error) {
	client := getHTTPClient()
	sem := getHostLimiter(p.APIURL, p.MaxConcurrency)
	attempts := p.MaxRetries + 1
	if attempts < 1 {
		attempts = 1
	}

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}

		release := func() {}
		if sem != nil {
			select {
			case sem <- struct{}{}:
				var once sync.Once
				release = func() { once.Do(func() { <-sem }) }
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		}

		req, err := http.NewRequestWithContext(ctx, "POST", p.APIURL, bytes.NewReader(jsonData))
		if err != nil {
			release()
			return nil, nil, fmt.Errorf("创建请求失败: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		if meta, ok := util.TTSRequestMetaFromContext(ctx); ok {
			if meta.Priority != "" {
				req.Header.Set("X-TTS-Priority", meta.Priority)
			}
			req.Header.Set("X-TTS-Buffer-Ms", strconv.Itoa(meta.BufferMs))
		}
		key, keyIdx := p.keyPool.next()
		if key != "" {
			req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", key))
		}

		resp, err := client.Do(req)
		if err != nil {
			release()
			lastErr = fmt.Errorf("发送OpenAI请求失败: %v", err)
			if ctx.Err() != nil || attempt+1 >= attempts {
				return nil, nil, lastErr
			}
			delay := parseRetryDelay(nil, attempt, p.RetryBaseDelay)
			log.Warnf("OpenAI TTS请求失败 (尝试 %d/%d), %v 后重试: %v", attempt+1, attempts, delay, err)
			select {
			case <-time.After(delay):
				continue
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		}

		if resp.StatusCode == http.StatusOK {
			return resp, release, nil
		}

		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		release()

		delay := parseRetryDelay(resp, attempt, p.RetryBaseDelay)
		if resp.StatusCode == http.StatusTooManyRequests {
			p.keyPool.markRateLimited(keyIdx, delay)
		}
		lastErr = fmt.Errorf("OpenAI API请求失败，状态码: %d, 响应: %s", resp.StatusCode, string(body))

		if !isRetryableStatus(resp.StatusCode) || attempt+1 >= attempts {
			return nil, nil, lastErr
		}
		// If we have another healthy key in the pool and hit 429, retry immediately with minimal delay.
		if resp.StatusCode == http.StatusTooManyRequests && p.keyPool != nil && len(p.keyPool.keys) > 1 {
			delay = 50 * time.Millisecond
		}
		log.Warnf("OpenAI TTS返回 %d (尝试 %d/%d), %v 后重试", resp.StatusCode, attempt+1, attempts, delay)
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	return nil, nil, lastErr
}

// TextToSpeech 将文本转换为语音，返回音频帧数据和错误
func (p *OpenAITTSProvider) TextToSpeech(ctx context.Context, text string, sampleRate int, channels int, frameDuration int) ([][]byte, error) {
	streamChan, err := p.TextToSpeechStream(ctx, text, sampleRate, channels, frameDuration)
	if err != nil {
		return nil, err
	}

	audioFrames := make([][]byte, 0, 32)
	for frame := range streamChan {
		audioFrames = append(audioFrames, frame)
	}
	if len(audioFrames) == 0 {
		return nil, fmt.Errorf("OpenAI TTS 返回音频为空")
	}
	return audioFrames, nil
}

// TextToSpeechStream 流式语音合成实现
func (p *OpenAITTSProvider) TextToSpeechStream(ctx context.Context, text string, sampleRate int, channels int, frameDuration int) (outputChan chan []byte, err error) {
	startTs := time.Now().UnixMilli()

	// 创建请求体
	reqBody := openAIRequest{
		Model:          p.Model,
		Input:          text,
		Voice:          p.Voice,
		ResponseFormat: p.ResponseFormat,
		Speed:          p.Speed,
		Stream:         p.Stream,
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("序列化请求失败: %v", err)
	}

	// 创建输出通道
	outputChan = make(chan []byte, 100)

	// 启动goroutine处理流式响应
	go func() {
		resp, release, err := p.doRequestWithRetry(ctx, jsonData)
		if err != nil {
			log.Errorf("%v", err)
			close(outputChan)
			return
		}
		defer release()
		defer resp.Body.Close()

		// 检查响应内容长度
		contentLength := resp.ContentLength
		log.Debugf("收到OpenAI TTS响应，Content-Length: %d", contentLength)

		// 判断Content-Length是否合理
		if contentLength == 0 {
			log.Errorf("OpenAI API返回空响应，Content-Length为0")
			close(outputChan)
			return
		}

		responseFormat := strings.ToLower(strings.TrimSpace(p.ResponseFormat))
		decoderFormat := responseFormat
		if responseFormat == "opus" {
			decoderFormat = "ogg_opus"
			contentTypeFormat := util.GetAudioFormatByMimeType(strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type"))))
			if contentTypeFormat == "ogg_opus" || contentTypeFormat == "opus" {
				decoderFormat = contentTypeFormat
			}
		}

		if decoderFormat != "mp3" && decoderFormat != "wav" && decoderFormat != "pcm" && decoderFormat != "opus" && decoderFormat != "ogg_opus" {
			log.Errorf("当前仅支持 mp3/wav/pcm/opus/ogg_opus 格式的流式合成")
			close(outputChan)
			return
		}

		decoder, err := util.CreateAudioDecoderWithSampleRate(ctx, resp.Body, outputChan, frameDuration, decoderFormat, sampleRate)
		if err != nil {
			log.Errorf("创建OpenAI音频解码器失败: %v", err)
			close(outputChan)
			return
		}
		if decoderFormat == "opus" {
			sourceChannels := channels
			if sourceChannels < 1 {
				sourceChannels = 1
			}
			decoder.WithFormat(beep.Format{
				SampleRate:  beep.SampleRate(util.NormalizeOpusSampleRate(sampleRate)),
				NumChannels: sourceChannels,
			})
		}

		if err := decoder.Run(startTs); err != nil {
			log.Errorf("OpenAI音频解码失败: %v", err)
			return
		}

		select {
		case <-ctx.Done():
			log.Debugf("OpenAI TTS流式合成取消, 文本: %s", text)
			return
		default:
			log.Infof("OpenAI TTS耗时: 从输入至获取音频数据结束耗时: %d ms", time.Now().UnixMilli()-startTs)
		}
	}()

	return outputChan, nil
}

// SetVoice 设置音色参数
func (p *OpenAITTSProvider) SetVoice(voiceConfig map[string]interface{}) error {
	if voice, ok := voiceConfig["voice"].(string); ok && voice != "" {
		p.Voice = voice
		return nil
	}
	return fmt.Errorf("无效的音色配置: 缺少 voice")
}

// Close 关闭资源（无状态 Provider，无需关闭）
func (p *OpenAITTSProvider) Close() error {
	return nil
}

// IsValid 检查资源是否有效
func (p *OpenAITTSProvider) IsValid() bool {
	return p != nil
}
