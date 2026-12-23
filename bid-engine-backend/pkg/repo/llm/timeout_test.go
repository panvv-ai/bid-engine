package llm

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestApplyTimeoutCapsLongParentDeadline(t *testing.T) {
	client := &openAIClient{cfg: &ProviderConfig{TimeoutSeconds: 2}}

	// 外层带 30 分钟长超时时，单次调用必须收紧到 TimeoutSeconds
	longCtx, longCancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer longCancel()
	gotCtx, gotCancel := client.applyTimeout(longCtx)
	defer gotCancel()
	dl, ok := gotCtx.Deadline()
	if !ok {
		t.Fatal("expected deadline on capped context")
	}
	if remain := time.Until(dl); remain > 3*time.Second || remain <= 0 {
		t.Fatalf("expected ~2s capped deadline, got %v", remain)
	}

	// 外层已有更短超时（300ms）时，必须保留更短的超时
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer shortCancel()
	gotShort, shortDone := client.applyTimeout(shortCtx)
	defer shortDone()
	dlShort, _ := gotShort.Deadline()
	if remain := time.Until(dlShort); remain > 500*time.Millisecond {
		t.Fatalf("expected shorter parent deadline to be preserved, got %v", remain)
	}
}

func TestChatOnceRetriesOnceAfterAttemptTimeout(t *testing.T) {
	oldBackoff := llmRetryBackoff
	llmRetryBackoff = []time.Duration{10 * time.Millisecond, 10 * time.Millisecond}
	defer func() { llmRetryBackoff = oldBackoff }()

	var calls int32
	cfg := &ProviderConfig{
		BaseURL:        "https://mock.llm.local/v1",
		EndpointPath:   "/chat/completions",
		APIKey:         "test-key",
		Model:          "glm-5.1",
		TimeoutSeconds: 1,
	}
	client := &openAIClient{
		logger:   zap.NewNop().Sugar(),
		provider: Provider("test"),
		cfg:      cfg,
		hc: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				n := atomic.AddInt32(&calls, 1)
				if n == 1 {
					// 首次请求模拟上游连接僵死，等待单次超时上限（1s）触发 ctx.Done
					<-r.Context().Done()
					return nil, r.Context().Err()
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)),
				}, nil
			}),
		},
	}

	// 模拟任务队列 30 分钟长超时，验证单次请求超时后可自动重试 1 次并成功
	parentCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	res, err := client.ChatOnce(parentCtx, &ChatRequest{
		Model:  "glm-5.1",
		Prompt: "hello",
	})
	if err != nil {
		t.Fatalf("expected retry after single attempt timeout to succeed, got err: %v", err)
	}
	if res == nil || res.Content != "ok" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("expected exactly 2 calls (1 timed out + 1 retry), got %d", got)
	}
}
