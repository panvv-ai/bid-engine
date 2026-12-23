// Package agentclient 是 Go 后端调用 Python bid-agent 服务的唯一出站 SDK。
//
// 职责：
//   - 统一注入 X-Internal-Token、X-Company-ID、X-User-ID，确保多租户上下文由 Go 鉴权层控制；
//   - 统一封装 JSON 请求、SSE 流式消费与 context 取消断流；
//   - 提供向量索引同步、检索及后续审标/评标/写标 Graph 调用的公共入口。
package agentclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	skbcfg "bid-engine/pkg/config"
)

// LLMConfig 透传给 bid-agent 的对话模型配置。
type LLMConfig struct {
	BaseURL             string  `json:"base_url"`
	APIKey              string  `json:"api_key"`
	Model               string  `json:"model"`
	EndpointPath        string  `json:"endpoint_path"`
	ContextWindowTokens int     `json:"context_window_tokens"`
	MaxOutputTokens     int     `json:"max_output_tokens"`
	Temperature         float64 `json:"temperature,omitempty"`
}

// EmbeddingConfig 透传给 bid-agent 的系统级 Embedding 配置。
type EmbeddingConfig struct {
	BaseURL      string `json:"base_url"`
	APIKey       string `json:"api_key"`
	Model        string `json:"model"`
	EndpointPath string `json:"endpoint_path"`
	Dimensions   int    `json:"dimensions"`
}

// MaterialImageMeta 素材关联图片元数据。
type MaterialImageMeta struct {
	ImageID     int64  `json:"image_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ObjectKey   string `json:"object_key"`
}

// MaterialIndexItem 推送至 idx_company_materials 的单条素材记录。
type MaterialIndexItem struct {
	MaterialID     int64               `json:"material_id"`
	MaterialType   string              `json:"material_type"`
	Name           string              `json:"name"`
	Description    string              `json:"description"`
	OcrText        string              `json:"ocr_text"`
	StructuredJSON map[string]any      `json:"structured_json"`
	ValidTo        *string             `json:"valid_to,omitempty"`
	ContractAmount *float64            `json:"contract_amount,omitempty"`
	Labels         []string            `json:"labels"`
	FileNames      []string            `json:"file_names,omitempty"`
	HasImages      bool                `json:"has_images"`
	ImageMeta      []MaterialImageMeta `json:"image_meta"`
}

// MaterialSearchRequest 企业素材混合检索请求。
type MaterialSearchRequest struct {
	EmbeddingConfig   EmbeddingConfig `json:"embedding_config"`
	Query             string          `json:"query"`
	MaterialType      string          `json:"material_type,omitempty"`
	ValidOnly         bool            `json:"valid_only"`
	MinContractAmount *float64        `json:"min_contract_amount,omitempty"`
	TopK              int             `json:"top_k"`
}

// MaterialSearchHit 企业素材混合检索命中项。
type MaterialSearchHit struct {
	MaterialID     int64            `json:"material_id"`
	MaterialType   string           `json:"material_type"`
	Name           string           `json:"name"`
	Description    string           `json:"description"`
	OcrText        string           `json:"ocr_text"`
	StructuredJSON map[string]any   `json:"structured_json"`
	ValidTo        *string          `json:"valid_to"`
	ContractAmount *float64         `json:"contract_amount"`
	Labels         []string         `json:"labels"`
	HasImages      bool             `json:"has_images"`
	ImageMeta      []map[string]any `json:"image_meta"`
	Score          float64          `json:"score"`
	DenseScore     float64          `json:"dense_score"`
	LexicalScore   float64          `json:"lexical_score"`
}

// UpsertResult 增量写入向量索引统计。
type UpsertResult struct {
	Upserted     int `json:"upserted"`
	EmbeddingDim int `json:"embedding_dim"`
}

// RebuildResult 索引重建统计。
type RebuildResult struct {
	Deleted      int `json:"deleted"`
	Upserted     int `json:"upserted"`
	EmbeddingDim int `json:"embedding_dim"`
}

// SSEEvent bid-agent 返回的单条 SSE 事件。
type SSEEvent struct {
	Event string
	Data  json.RawMessage
}

// Client bid-agent 出站客户端接口。
type Client interface {
	Healthz(ctx context.Context) error
	UpsertMaterials(ctx context.Context, companyID, userID int64, embCfg EmbeddingConfig, items []MaterialIndexItem) (*UpsertResult, error)
	DeleteMaterial(ctx context.Context, companyID, userID int64, materialType string, materialID int64) error
	RebuildMaterials(ctx context.Context, companyID, userID int64, embCfg EmbeddingConfig, materialType string, items []MaterialIndexItem) (*RebuildResult, error)
	SearchMaterials(ctx context.Context, companyID, userID int64, req MaterialSearchRequest) ([]MaterialSearchHit, error)
	UpsertBidPages(ctx context.Context, companyID, userID, projectID int64, embCfg EmbeddingConfig, pages []BidPageIndexItem) (*BidPagesUpsertResult, error)
	DeleteBidPages(ctx context.Context, companyID, userID, projectID, fileID int64) error
	DeleteReviewCheckpoints(ctx context.Context, companyID, userID, projectID, itemID int64) error
	DeleteConsistencyCheckpoint(ctx context.Context, companyID, userID, projectID int64) error
	RunReviewStream(ctx context.Context, companyID, userID int64, req ReviewRunRequest, onEvent func(SSEEvent) error) error
	RunConsistencyStream(ctx context.Context, companyID, userID int64, req ReviewConsistencyRequest, onEvent func(SSEEvent) error) error
	RecheckReview(ctx context.Context, companyID, userID int64, req ReviewRecheckRequest) ([]ReviewItemEventPayload, error)
	ResumeReview(ctx context.Context, companyID, userID int64, req ReviewResumeRequest) (*ReviewResumeResponse, error)
	UpsertTenderBlocks(ctx context.Context, companyID, userID, projectID, runID int64, embCfg *EmbeddingConfig, blocks []TenderBlockIndexItem, replaceProject bool) (*TenderBlocksUpsertResult, error)
	DeleteTenderBlocks(ctx context.Context, companyID, userID, projectID int64, blockType string) error
	GetTenderBlocksStatus(ctx context.Context, companyID, userID, projectID int64) (*TenderBlocksStatus, error)
	RunTenderInsight(ctx context.Context, companyID, userID int64, req TenderInsightRunRequest) (*TenderInsightRunResponse, error)
	AskChatStream(ctx context.Context, companyID, userID int64, req AskChatRequest, onEvent func(SSEEvent) error) error
	AskResumeStream(ctx context.Context, companyID, userID int64, req AskResumeRequest, onEvent func(SSEEvent) error) error
	GetAskSessionMessages(ctx context.Context, companyID, userID int64, sessionID string) (*AskSessionMessagesResp, error)
	DeleteAskSession(ctx context.Context, companyID, userID int64, sessionID string) error
	BatchDeleteAskSessions(ctx context.Context, companyID, userID int64, sessions []AskSessionRef) error
	ListAskMemories(ctx context.Context, companyID, userID int64) ([]AskMemoryItem, error)
	UpsertAskMemory(ctx context.Context, companyID, userID int64, req AskMemoryUpsertRequest) (*AskMemoryItem, error)
	DeleteAskMemory(ctx context.Context, companyID, userID int64, key string) error
	RunBidGenStream(ctx context.Context, companyID, userID int64, req BidGenRunRequest, onEvent func(SSEEvent) error) error
	ResumeBidGenStream(ctx context.Context, companyID, userID int64, req BidGenResumeRequest, onEvent func(SSEEvent) error) error
	DeleteBidGenProjectState(ctx context.Context, companyID, userID, projectID int64) error
	RunTenderInsightStream(ctx context.Context, companyID, userID int64, req TenderInsightRunRequest, onEvent func(SSEEvent) error) error
	RunBlueprintGenerateStream(ctx context.Context, companyID, userID int64, req BlueprintGenerateRequest, onEvent func(SSEEvent) error) error
	RunBlueprintRefineStream(ctx context.Context, companyID, userID int64, req BlueprintRefineRequest, onEvent func(SSEEvent) error) error
	UndoBlueprintRefine(ctx context.Context, companyID, userID int64, req BlueprintUndoRequest) (*BlueprintResultResponse, error)
	ParseTemplateOutline(ctx context.Context, companyID, userID int64, req TemplateOutlineParseRequest) (*TemplateOutlineParseResponse, error)
	RunOutlineChatStream(ctx context.Context, companyID, userID int64, req OutlineChatRequest, onEvent func(SSEEvent) error) error
	PostSSE(ctx context.Context, path string, companyID, userID int64, payload any, onEvent func(SSEEvent) error) error
}

type clientImpl struct {
	baseURL       string
	internalToken string
	httpClient    *http.Client
	sseClient     *http.Client
}

var (
	instance Client
	once     sync.Once
)

// GetInstance 返回默认配置的 bid-agent 单例客户端。
func GetInstance() Client {
	once.Do(func() {
		baseURL := firstNonEmpty(
			os.Getenv("BID_AGENT_BASE_URL"),
			skbcfg.Get("bid_agent.base_url"),
			"http://127.0.0.1:5012",
		)
		token := firstNonEmpty(
			os.Getenv("BID_AGENT_INTERNAL_TOKEN"),
			skbcfg.Get("bid_agent.internal_token"),
		)
		timeoutSec := 180
		if raw := firstNonEmpty(os.Getenv("BID_AGENT_TIMEOUT_SEC"), skbcfg.Get("bid_agent.timeout_sec")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				timeoutSec = n
			}
		}
		instance = NewClient(baseURL, token, time.Duration(timeoutSec)*time.Second)
	})
	return instance
}

// NewClient 构造自定义参数的 bid-agent 客户端（便于测试与定制超时）。
func NewClient(baseURL, internalToken string, timeout time.Duration) Client {
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	return &clientImpl{
		baseURL:       strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		internalToken: strings.TrimSpace(internalToken),
		httpClient:    &http.Client{Timeout: timeout},
		// SSE 长连接不设 Client.Timeout，由调用方 ctx 精确控制生命周期与取消
		sseClient: &http.Client{},
	}
}

func (c *clientImpl) Healthz(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("bid-agent healthz HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (c *clientImpl) UpsertMaterials(
	ctx context.Context,
	companyID, userID int64,
	embCfg EmbeddingConfig,
	items []MaterialIndexItem,
) (*UpsertResult, error) {
	if len(items) == 0 {
		return &UpsertResult{}, nil
	}
	body := map[string]any{
		"embedding_config": embCfg,
		"items":            items,
	}
	var out UpsertResult
	if err := c.doJSON(ctx, http.MethodPost, "/v1/index/materials", companyID, userID, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *clientImpl) DeleteMaterial(
	ctx context.Context,
	companyID, userID int64,
	materialType string,
	materialID int64,
) error {
	path := fmt.Sprintf("/v1/index/materials/%s/%d", materialType, materialID)
	return c.doJSON(ctx, http.MethodDelete, path, companyID, userID, nil, nil)
}

func (c *clientImpl) RebuildMaterials(
	ctx context.Context,
	companyID, userID int64,
	embCfg EmbeddingConfig,
	materialType string,
	items []MaterialIndexItem,
) (*RebuildResult, error) {
	if items == nil {
		items = []MaterialIndexItem{}
	}
	body := map[string]any{
		"embedding_config": embCfg,
		"items":            items,
	}
	if mt := strings.TrimSpace(materialType); mt != "" {
		body["material_type"] = mt
	}
	var out RebuildResult
	if err := c.doJSON(ctx, http.MethodPost, "/v1/index/materials/rebuild", companyID, userID, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *clientImpl) SearchMaterials(
	ctx context.Context,
	companyID, userID int64,
	req MaterialSearchRequest,
) ([]MaterialSearchHit, error) {
	if req.TopK <= 0 {
		req.TopK = 8
	}
	var resp struct {
		OK   bool                `json:"ok"`
		Hits []MaterialSearchHit `json:"hits"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/v1/index/materials/search", companyID, userID, req, &resp); err != nil {
		return nil, err
	}
	return resp.Hits, nil
}

func (c *clientImpl) PostSSE(
	ctx context.Context,
	path string,
	companyID, userID int64,
	payload any,
	onEvent func(SSEEvent) error,
) error {
	if onEvent == nil {
		return errors.New("agentclient: onEvent callback is required")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	url := c.baseURL + "/" + strings.TrimLeft(path, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	c.applyHeaders(req, companyID, userID)
	req.Header.Set("Accept", "text/event-stream")

	resp, err := c.sseClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		preview, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("bid-agent SSE %s HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(preview)))
	}

	scanner := bufio.NewScanner(resp.Body)
	// 支持单条事件最大 4MB（例如整章正文或结构化审标证据）
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	var eventName string
	var dataLines []string

	flush := func() error {
		if len(dataLines) == 0 && eventName == "" {
			return nil
		}
		joined := strings.Join(dataLines, "\n")
		evt := SSEEvent{
			Event: eventName,
			Data:  json.RawMessage(joined),
		}
		eventName = ""
		dataLines = dataLines[:0]
		if evt.Event == "" && len(bytes.TrimSpace(evt.Data)) == 0 {
			return nil
		}
		return onEvent(evt)
	}

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := scanner.Text()
		if line == "" {
			if err := flush(); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			// 心跳注释行，忽略
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return flush()
}

func (c *clientImpl) doJSON(
	ctx context.Context,
	method string,
	path string,
	companyID, userID int64,
	payload any,
	out any,
) error {
	return c.doJSONWithClient(c.httpClient, ctx, method, path, companyID, userID, payload, out)
}

func (c *clientImpl) doJSONWithClient(
	httpCli *http.Client,
	ctx context.Context,
	method string,
	path string,
	companyID, userID int64,
	payload any,
	out any,
) error {
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	url := c.baseURL + "/" + strings.TrimLeft(path, "/")
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return err
	}
	c.applyHeaders(req, companyID, userID)

	resp, err := httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		preview := strings.TrimSpace(string(respBytes))
		if len(preview) > 512 {
			preview = preview[:512]
		}
		return fmt.Errorf("bid-agent %s %s HTTP %d: %s", method, path, resp.StatusCode, preview)
	}
	if out != nil && len(bytes.TrimSpace(respBytes)) > 0 {
		if err := json.Unmarshal(respBytes, out); err != nil {
			return fmt.Errorf("decode bid-agent response: %w", err)
		}
	}
	return nil
}

func (c *clientImpl) applyHeaders(req *http.Request, companyID, userID int64) {
	req.Header.Set("Content-Type", "application/json")
	if c.internalToken != "" {
		req.Header.Set("X-Internal-Token", c.internalToken)
	}
	if companyID > 0 {
		req.Header.Set("X-Company-ID", strconv.FormatInt(companyID, 10))
	}
	if userID > 0 {
		req.Header.Set("X-User-ID", strconv.FormatInt(userID, 10))
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
