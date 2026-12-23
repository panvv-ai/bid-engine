package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"go.uber.org/zap"
)

type llmRoundTripFunc func(*http.Request) (*http.Response, error)

func (f llmRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestResolveThinkingExtraByProvider(t *testing.T) {
	if got := resolveThinkingExtra("https://dashscope.aliyuncs.com/compatible-mode/v1", "glm-5.1", ThinkingOff); got == nil || got["enable_thinking"] != false {
		t.Fatalf("expected DashScope enable_thinking=false, got %#v", got)
	}
	if got := resolveThinkingExtra("https://open.bigmodel.cn/api/paas/v4", "glm-4.5", ThinkingOff); got == nil || got["thinking"] == nil {
		t.Fatalf("expected BigModel thinking disabled, got %#v", got)
	}
	if got := resolveThinkingExtra("https://api.openai.com/v1", "gpt-5", ThinkingOff); got == nil || got["reasoning_effort"] != "low" {
		t.Fatalf("expected OpenAI reasoning_effort=low, got %#v", got)
	}
	if got := resolveThinkingExtra("https://custom.unknown.example/v1", "custom-model", ThinkingOff); got != nil {
		t.Fatalf("expected nil for unknown generic provider/model, got %#v", got)
	}
	if got := resolveThinkingExtra("https://dashscope.aliyuncs.com/compatible-mode/v1", "glm-5.1", ThinkingDefault); got != nil {
		t.Fatalf("expected nil for ThinkingDefault, got %#v", got)
	}
}

func TestOpenAIClientThinkingParamFallbackAndCache(t *testing.T) {
	endpoint := "https://dashscope.test-fallback.local/v1"
	model := "glm-5.1-test"
	defer unsupportedThinkingEndpoints.Delete(thinkingSupportKey(endpoint+"/chat/completions", model))

	var calls atomic.Int32
	client := &openAIClient{
		logger:   zap.NewNop().Sugar(),
		provider: "dashscope",
		cfg: &ProviderConfig{
			BaseURL:      endpoint,
			EndpointPath: "/chat/completions",
			APIKey:       "sk-test",
			Model:        model,
		},
		hc: &http.Client{
			Transport: llmRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				body, _ := io.ReadAll(r.Body)
				var payload map[string]any
				_ = json.Unmarshal(body, &payload)
				if _, has := payload["enable_thinking"]; has {
					return &http.Response{
						StatusCode: http.StatusBadRequest,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(bytes.NewBufferString(`{"error":{"message":"unknown field: enable_thinking"}}`)),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewBufferString(`{"choices":[{"message":{"content":"{\"ok\":true}"},"finish_reason":"stop"}]}`)),
				}, nil
			}),
		},
	}

	res, err := client.ChatOnce(context.Background(), &ChatRequest{
		Prompt:       "hello",
		ThinkingMode: ThinkingOff,
	})
	if err != nil {
		t.Fatalf("expected transparent fallback, got err: %v", err)
	}
	if res == nil || res.Content != `{"ok":true}` {
		t.Fatalf("unexpected result: %+v", res)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 calls (initial reject + fallback), got %d", calls.Load())
	}
	if !isThinkingParamUnsupported(endpoint+"/chat/completions", model) {
		t.Fatalf("expected endpoint+model to be cached as unsupported")
	}

	// 第二次调用应直接跳过 enable_thinking，仅发 1 次请求
	if _, err := client.ChatOnce(context.Background(), &ChatRequest{
		Prompt:       "hello again",
		ThinkingMode: ThinkingOff,
	}); err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if calls.Load() != 3 {
		t.Fatalf("expected 3 total calls (cached skip on 2nd), got %d", calls.Load())
	}
}
