package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// EmbeddingTestResult Embedding 模型连通性测试结果。
type EmbeddingTestResult struct {
	Model      string
	Dimensions int
	Latency    time.Duration
}

// TestEmbeddingConnection 向 OpenAI 兼容 /embeddings 端点发送一次极简向量化请求验证连通性与维度。
func (s *svcImpl) TestEmbeddingConnection(
	ctx context.Context,
	baseURL string,
	endpointPath string,
	apiKey string,
	modelName string,
	dimensions int,
	timeout time.Duration,
) (*EmbeddingTestResult, error) {
	baseURL = strings.TrimSpace(baseURL)
	apiKey = strings.TrimSpace(apiKey)
	modelName = strings.TrimSpace(modelName)
	endpointPath = strings.TrimSpace(endpointPath)
	if baseURL == "" || apiKey == "" || modelName == "" {
		return nil, fmt.Errorf("%w: 配置不完整（base_url/api_key/model 不能为空）", ErrLLMNotConfigured)
	}
	if endpointPath == "" {
		endpointPath = "/embeddings"
	}
	if timeout <= 0 {
		timeout = testDefaultTimeout
	}

	endpoint := joinEmbeddingEndpoint(baseURL, endpointPath)
	testCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	dim, actualModel, err := callEmbeddingProbe(testCtx, endpoint, apiKey, modelName, dimensions)
	if err != nil {
		return nil, err
	}
	if actualModel == "" {
		actualModel = modelName
	}
	return &EmbeddingTestResult{
		Model:      actualModel,
		Dimensions: dim,
		Latency:    time.Since(start),
	}, nil
}

func joinEmbeddingEndpoint(baseURL, endpointPath string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	path := strings.TrimSpace(endpointPath)
	if path == "" {
		return base
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if strings.HasSuffix(base, path) {
		return base
	}
	return base + path
}

func callEmbeddingProbe(
	ctx context.Context,
	endpoint string,
	apiKey string,
	modelName string,
	dimensions int,
) (int, string, error) {
	send := func(withDim bool) (int, []byte, error) {
		payload := map[string]any{
			"model": modelName,
			"input": []string{"ping"},
		}
		if withDim && dimensions > 0 {
			payload["dimensions"] = dimensions
		}
		rawBody, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")

		client := &http.Client{}
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if err != nil {
			return resp.StatusCode, nil, err
		}
		return resp.StatusCode, body, nil
	}

	statusCode, body, err := send(dimensions > 0)
	if err != nil {
		return 0, "", fmt.Errorf("请求 Embedding 端点失败: %w", err)
	}
	// 部分兼容服务不支持可选 dimensions 参数，400 时自动去掉 dimensions 重试一次
	if statusCode == http.StatusBadRequest && dimensions > 0 {
		statusCode, body, err = send(false)
		if err != nil {
			return 0, "", fmt.Errorf("请求 Embedding 端点失败: %w", err)
		}
	}
	if statusCode >= 400 {
		preview := strings.TrimSpace(string(body))
		if len(preview) > 240 {
			preview = preview[:240]
		}
		return 0, "", fmt.Errorf("Embedding 服务返回 HTTP %d: %s", statusCode, preview)
	}

	var parsed struct {
		Model string `json:"model"`
		Data  []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return 0, "", fmt.Errorf("解析 Embedding 响应失败: %w", err)
	}
	if len(parsed.Data) == 0 || len(parsed.Data[0].Embedding) == 0 {
		return 0, "", fmt.Errorf("Embedding 服务未返回有效向量")
	}
	return len(parsed.Data[0].Embedding), strings.TrimSpace(parsed.Model), nil
}
