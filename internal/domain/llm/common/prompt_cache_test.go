package common

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestWrapPromptCacheHTTPClient_OpenAIInjectsKeyAndUsage(t *testing.T) {
	var captured map[string]interface{}
	var gotUsage PromptCacheUsage
	usageCalled := false

	base := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			raw, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if err := json.Unmarshal(raw, &captured); err != nil {
				t.Fatalf("unmarshal request: %v", err)
			}
			sse := strings.Join([]string{
				`data: {"id":"chatcmpl-1","choices":[{"delta":{"content":"Xin chào"}}]}`,
				``,
				`data: {"id":"chatcmpl-1","choices":[],"usage":{"prompt_tokens":1536,"completion_tokens":24,"prompt_tokens_details":{"cached_tokens":1280}}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n")
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(sse)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	client := WrapPromptCacheHTTPClient("openai", "https://api.openai.com/v1", "gpt-5.4-mini", base)
	rt, ok := client.Transport.(*promptCacheRoundTripper)
	if !ok {
		t.Fatalf("expected promptCacheRoundTripper, got %T", client.Transport)
	}
	rt.onUsage = func(provider, model string, usage PromptCacheUsage) {
		usageCalled = true
		gotUsage = usage
		if provider != "openai" || model != "gpt-5.4-mini" {
			t.Errorf("unexpected provider=%q model=%q", provider, model)
		}
	}

	ctx := WithPromptCacheKey(context.Background(), "xiaozhi:agent-2")
	reqBody := `{"model":"gpt-5.4-mini","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/chat/completions", bytes.NewBufferString(reqBody))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("client.Do: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if captured["prompt_cache_key"] != "xiaozhi:agent-2" {
		t.Fatalf("expected prompt_cache_key=xiaozhi:agent-2, got %#v", captured["prompt_cache_key"])
	}
	streamOpts, ok := captured["stream_options"].(map[string]interface{})
	if !ok || streamOpts["include_usage"] != true {
		t.Fatalf("expected stream_options.include_usage=true, got %#v", captured["stream_options"])
	}
	if !usageCalled {
		t.Fatal("expected usage callback to be invoked")
	}
	if gotUsage.PromptTokens != 1536 || gotUsage.CachedTokens != 1280 || gotUsage.CompletionTokens != 24 {
		t.Fatalf("unexpected usage: %+v", gotUsage)
	}
}

func TestWrapPromptCacheHTTPClient_DeepSeekSkipsCacheKeyAndReadsHitTokens(t *testing.T) {
	var captured map[string]interface{}
	var gotUsage PromptCacheUsage
	usageCalled := false

	base := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			raw, _ := io.ReadAll(req.Body)
			_ = json.Unmarshal(raw, &captured)
			sse := strings.Join([]string{
				`data: {"id":"ds-1","choices":[{"delta":{"content":"Chào bạn"}}]}`,
				``,
				`data: {"id":"ds-1","choices":[],"usage":{"prompt_tokens":640,"completion_tokens":18,"prompt_cache_hit_tokens":576,"prompt_cache_miss_tokens":64}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n")
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(sse)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	client := WrapPromptCacheHTTPClient("deepseek", "https://api.deepseek.com/v1", "deepseek-chat", base)
	rt := client.Transport.(*promptCacheRoundTripper)
	rt.onUsage = func(provider, model string, usage PromptCacheUsage) {
		usageCalled = true
		gotUsage = usage
	}

	ctx := WithPromptCacheKey(context.Background(), "xiaozhi:agent-2")
	reqBody := `{"model":"deepseek-chat","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.deepseek.com/v1/chat/completions", bytes.NewBufferString(reqBody))

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("client.Do: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if _, exists := captured["prompt_cache_key"]; exists {
		t.Fatalf("expected DeepSeek request NOT to include prompt_cache_key, got %#v", captured["prompt_cache_key"])
	}
	streamOpts, ok := captured["stream_options"].(map[string]interface{})
	if !ok || streamOpts["include_usage"] != true {
		t.Fatalf("expected stream_options.include_usage=true for DeepSeek, got %#v", captured["stream_options"])
	}
	if !usageCalled || gotUsage.PromptTokens != 640 || gotUsage.CachedTokens != 576 {
		t.Fatalf("unexpected DeepSeek usage: called=%v usage=%+v", usageCalled, gotUsage)
	}
}

func TestWrapPromptCacheHTTPClient_SkipsThirdPartyProxy(t *testing.T) {
	base := &http.Client{}
	wrapped := WrapPromptCacheHTTPClient("openai", "https://custom-proxy.internal/v1", "gpt-4o", base)
	if wrapped != base {
		t.Fatal("expected custom third-party proxy base_url not to be wrapped")
	}
}

func TestWithPromptCacheKey_TruncatesLongKey(t *testing.T) {
	longKey := strings.Repeat("a", 80)
	ctx := WithPromptCacheKey(context.Background(), longKey)
	got := PromptCacheKeyFromContext(ctx)
	if len(got) != maxPromptCacheKeyLen {
		t.Fatalf("expected length %d, got %d", maxPromptCacheKeyLen, len(got))
	}
}
