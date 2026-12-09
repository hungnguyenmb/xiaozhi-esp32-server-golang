package common

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	log "xiaozhi-esp32-server-golang/logger"
)

type promptCacheContextKey struct{}

const (
	maxPromptCacheKeyLen = 64
	usageTailBufferBytes = 16 * 1024
)

// PromptCacheUsage captures token usage and prompt cache hit statistics returned by LLM APIs.
type PromptCacheUsage struct {
	PromptTokens     int
	CachedTokens     int
	CompletionTokens int
}

// HitRate returns the cached token ratio as a percentage in [0, 100].
func (u PromptCacheUsage) HitRate() float64 {
	if u.PromptTokens <= 0 || u.CachedTokens <= 0 {
		return 0
	}
	rate := float64(u.CachedTokens) * 100.0 / float64(u.PromptTokens)
	if rate > 100 {
		return 100
	}
	return rate
}

// WithPromptCacheKey attaches a stable prompt_cache_key to ctx for OpenAI prompt caching routing.
func WithPromptCacheKey(ctx context.Context, key string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	key = sanitizePromptCacheKey(key)
	if key == "" {
		return ctx
	}
	return context.WithValue(ctx, promptCacheContextKey{}, key)
}

// PromptCacheKeyFromContext extracts the prompt_cache_key stored in ctx, if any.
func PromptCacheKeyFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if key, ok := ctx.Value(promptCacheContextKey{}).(string); ok {
		return key
	}
	return ""
}

func sanitizePromptCacheKey(key string) string {
	key = strings.TrimSpace(key)
	if len(key) > maxPromptCacheKeyLen {
		key = key[:maxPromptCacheKeyLen]
	}
	return key
}

// IsOpenAIEndpoint returns true when the request targets the official OpenAI API.
func IsOpenAIEndpoint(provider, baseURL string) bool {
	provider = strings.ToLower(strings.TrimSpace(provider))
	host := extractURLHost(baseURL)
	if host != "" {
		return host == "api.openai.com" || strings.HasSuffix(host, ".openai.com")
	}
	return provider == "openai"
}

// IsDeepSeekEndpoint returns true when the request targets the official DeepSeek API.
func IsDeepSeekEndpoint(provider, baseURL string) bool {
	provider = strings.ToLower(strings.TrimSpace(provider))
	host := extractURLHost(baseURL)
	if host != "" {
		return host == "api.deepseek.com" || strings.HasSuffix(host, ".deepseek.com")
	}
	return provider == "deepseek"
}

func extractURLHost(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

// WrapPromptCacheHTTPClient wraps base with an HTTP RoundTripper that:
//   - injects prompt_cache_key for official OpenAI endpoints (when present in ctx),
//   - enables stream_options.include_usage on streaming OpenAI/DeepSeek requests, and
//   - observes and logs prompt cache hit metrics from the response usage payload.
//
// For other providers or custom third-party proxy URLs, base is returned unchanged.
func WrapPromptCacheHTTPClient(provider, baseURL, modelName string, base *http.Client) *http.Client {
	isOpenAI := IsOpenAIEndpoint(provider, baseURL)
	isDeepSeek := IsDeepSeekEndpoint(provider, baseURL)
	if !isOpenAI && !isDeepSeek {
		return base
	}

	if base == nil {
		base = &http.Client{}
	}
	transport := base.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}

	resolvedProvider := strings.ToLower(strings.TrimSpace(provider))
	if resolvedProvider == "" {
		if isOpenAI {
			resolvedProvider = "openai"
		} else if isDeepSeek {
			resolvedProvider = "deepseek"
		}
	}

	cloned := *base
	cloned.Transport = &promptCacheRoundTripper{
		base:       transport,
		provider:   resolvedProvider,
		model:      strings.TrimSpace(modelName),
		isOpenAI:   isOpenAI,
		isDeepSeek: isDeepSeek,
	}
	return &cloned
}

type promptCacheRoundTripper struct {
	base       http.RoundTripper
	provider   string
	model      string
	isOpenAI   bool
	isDeepSeek bool
	onUsage    func(provider, model string, usage PromptCacheUsage)
}

func (t *promptCacheRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.Method != http.MethodPost || req.Body == nil {
		return t.base.RoundTrip(req)
	}

	bodyBytes, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	_ = req.Body.Close()

	outReq := cloneRequestBody(req, bodyBytes)
	modelName := t.model

	if len(bytes.TrimSpace(bodyBytes)) > 0 {
		var payload map[string]interface{}
		if err := json.Unmarshal(bodyBytes, &payload); err == nil && payload != nil {
			if m, ok := payload["model"].(string); ok && strings.TrimSpace(m) != "" {
				modelName = strings.TrimSpace(m)
			}
			if t.rewritePayload(req.Context(), payload) {
				if newBody, err := json.Marshal(payload); err == nil {
					outReq = cloneRequestBody(req, newBody)
				}
			}
		}
	}

	resp, err := t.base.RoundTrip(outReq)
	if err != nil || resp == nil || resp.Body == nil || resp.StatusCode != http.StatusOK {
		return resp, err
	}

	resp.Body = &usageObserverReadCloser{
		ReadCloser: resp.Body,
		provider:   t.provider,
		model:      modelName,
		onUsage:    t.onUsage,
	}
	return resp, nil
}

func (t *promptCacheRoundTripper) rewritePayload(ctx context.Context, payload map[string]interface{}) bool {
	rewritten := false

	if t.isOpenAI {
		if _, exists := payload["prompt_cache_key"]; !exists {
			if cacheKey := PromptCacheKeyFromContext(ctx); cacheKey != "" {
				payload["prompt_cache_key"] = cacheKey
				rewritten = true
			}
		}
	}

	if t.isOpenAI || t.isDeepSeek {
		if streamVal, ok := payload["stream"].(bool); ok && streamVal {
			if _, exists := payload["stream_options"]; !exists {
				payload["stream_options"] = map[string]interface{}{
					"include_usage": true,
				}
				rewritten = true
			}
		}
	}

	return rewritten
}

func cloneRequestBody(req *http.Request, body []byte) *http.Request {
	cloned := req.Clone(req.Context())
	cloned.Body = io.NopCloser(bytes.NewReader(body))
	cloned.ContentLength = int64(len(body))
	cloned.Header = req.Header.Clone()
	if len(body) > 0 {
		cloned.Header.Set("Content-Length", strconv.Itoa(len(body)))
	} else {
		cloned.Header.Del("Content-Length")
	}
	return cloned
}

type usageObserverReadCloser struct {
	io.ReadCloser
	provider string
	model    string
	onUsage  func(provider, model string, usage PromptCacheUsage)

	mu       sync.Mutex
	tail     []byte
	reported bool
}

func (u *usageObserverReadCloser) Read(p []byte) (int, error) {
	n, err := u.ReadCloser.Read(p)
	if n > 0 {
		u.mu.Lock()
		u.tail = appendTail(u.tail, p[:n], usageTailBufferBytes)
		u.mu.Unlock()
	}
	if err == io.EOF {
		u.reportOnce()
	}
	return n, err
}

func (u *usageObserverReadCloser) Close() error {
	u.reportOnce()
	return u.ReadCloser.Close()
}

func (u *usageObserverReadCloser) reportOnce() {
	u.mu.Lock()
	if u.reported {
		u.mu.Unlock()
		return
	}
	u.reported = true
	snapshot := make([]byte, len(u.tail))
	copy(snapshot, u.tail)
	u.mu.Unlock()

	usage, ok := ExtractPromptCacheUsage(snapshot)
	if !ok {
		return
	}

	if u.onUsage != nil {
		u.onUsage(u.provider, u.model, usage)
		return
	}

	log.Infof(
		"[LLM-Cache] provider=%s model=%s prompt_tokens=%d cached_tokens=%d cache_hit_rate=%.1f%% completion_tokens=%d",
		u.provider,
		u.model,
		usage.PromptTokens,
		usage.CachedTokens,
		usage.HitRate(),
		usage.CompletionTokens,
	)
}

func appendTail(buf, chunk []byte, maxBytes int) []byte {
	if len(chunk) >= maxBytes {
		return append(buf[:0], chunk[len(chunk)-maxBytes:]...)
	}
	total := len(buf) + len(chunk)
	if total <= maxBytes {
		return append(buf, chunk...)
	}
	drop := total - maxBytes
	copy(buf, buf[drop:])
	buf = buf[:len(buf)-drop]
	return append(buf, chunk...)
}

type rawUsageEnvelope struct {
	Usage *rawUsagePayload `json:"usage"`
}

type rawUsagePayload struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	PromptCacheHit      int `json:"prompt_cache_hit_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

// ExtractPromptCacheUsage parses OpenAI or DeepSeek usage statistics from either
// a non-streaming JSON response or the tail of an SSE stream.
func ExtractPromptCacheUsage(data []byte) (PromptCacheUsage, bool) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return PromptCacheUsage{}, false
	}

	// Fast path: non-streaming single JSON response.
	if trimmed[0] == '{' {
		if usage, ok := parseUsageJSON(trimmed); ok {
			return usage, true
		}
	}

	// SSE stream: scan lines from the end so we pick up the final usage chunk quickly.
	lines := bytes.Split(trimmed, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}
		if bytes.HasPrefix(line, []byte("data:")) {
			line = bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		}
		if len(line) == 0 || bytes.Equal(line, []byte("[DONE]")) || line[0] != '{' {
			continue
		}
		if usage, ok := parseUsageJSON(line); ok {
			return usage, true
		}
	}

	return PromptCacheUsage{}, false
}

func parseUsageJSON(raw []byte) (PromptCacheUsage, bool) {
	if !bytes.Contains(raw, []byte(`"usage"`)) {
		return PromptCacheUsage{}, false
	}
	var env rawUsageEnvelope
	if err := json.Unmarshal(raw, &env); err != nil || env.Usage == nil {
		return PromptCacheUsage{}, false
	}
	if env.Usage.PromptTokens <= 0 {
		return PromptCacheUsage{}, false
	}

	cached := env.Usage.PromptCacheHit
	if env.Usage.PromptTokensDetails != nil && env.Usage.PromptTokensDetails.CachedTokens > cached {
		cached = env.Usage.PromptTokensDetails.CachedTokens
	}

	return PromptCacheUsage{
		PromptTokens:     env.Usage.PromptTokens,
		CachedTokens:     cached,
		CompletionTokens: env.Usage.CompletionTokens,
	}, true
}
