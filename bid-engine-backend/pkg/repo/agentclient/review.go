package agentclient

import (
	"context"
	"fmt"
	"net/http"
)

// ================================================================
// Stage 1: 投标页向量索引 & 审标 LangGraph 调用契约
// ================================================================

// BidPageIndexItem 推送至 idx_bid_pages 的单页记录。
type BidPageIndexItem struct {
	FileID   int64  `json:"file_id"`
	FileName string `json:"file_name"`
	PageNo   int32  `json:"page_no"`
	Content  string `json:"content"`
	IsTOC    bool   `json:"is_toc"`
}

// BidPagesUpsertResult 投标页索引写入结果。
type BidPagesUpsertResult struct {
	Upserted     int `json:"upserted"`
	Embedded     int `json:"embedded"`
	EmbeddingDim int `json:"embedding_dim"`
}

// ReviewChecklistItemInput 传入 bid-agent 的单条审核清单项。
type ReviewChecklistItemInput struct {
	ID               int64  `json:"id"`
	ItemKey          string `json:"item_key"`
	Dimension        string `json:"dimension"`
	Category         string `json:"category"`
	Title            string `json:"title"`
	Requirement      string `json:"requirement"`
	ExpectedEvidence string `json:"expected_evidence"`
	Severity         string `json:"severity"`
	TenderPage       int32  `json:"tender_page"`
	TenderQuote      string `json:"tender_quote"`
	IsDeep           bool   `json:"is_deep"`
}

// ReviewEvidenceDTO bid-agent 返回的单条多源证据（tender / bid / material）。
type ReviewEvidenceDTO struct {
	Side     string `json:"side"`
	FileID   int64  `json:"file_id"`
	FileName string `json:"file_name"`
	PageNo   int32  `json:"page_no"`
	Quote    string `json:"quote"`
}

// ReviewVerdictDTO bid-agent 返回的结构化判定结论。
type ReviewVerdictDTO struct {
	Status     string              `json:"status"`
	Severity   string              `json:"severity"`
	Reason     string              `json:"reason"`
	Suggestion string              `json:"suggestion"`
	Confidence string              `json:"confidence"`
	Evidences  []ReviewEvidenceDTO `json:"evidences"`
}

// ReviewItemEventPayload SSE 或复检返回的单条审核结果载荷。
type ReviewItemEventPayload struct {
	Event        string                   `json:"event"`
	ItemID       int64                    `json:"item_id"`
	ThreadID     string                   `json:"thread_id"`
	Reason       string                   `json:"reason,omitempty"`
	CheckedPages []int32                  `json:"checked_pages,omitempty"`
	Verdict      *ReviewVerdictDTO        `json:"verdict,omitempty"`
	Model        string                   `json:"model,omitempty"`
	LatencyMS    int64                    `json:"latency_ms,omitempty"`
	Error        string                   `json:"error,omitempty"`
	Traces       []AgentTraceEventPayload `json:"traces,omitempty"`
}

// ReviewRunRequest 整项目审标 SSE 请求。
type ReviewRunRequest struct {
	ProjectID       int64                      `json:"project_id"`
	LLMConfig       LLMConfig                  `json:"llm_config"`
	EmbeddingConfig EmbeddingConfig            `json:"embedding_config"`
	Items           []ReviewChecklistItemInput `json:"items"`
	EnableHITL      bool                       `json:"enable_hitl"`
	MaxConcurrency  int                        `json:"max_concurrency"`
}

// ReviewRecheckRequest 单项/按维度复检请求。
type ReviewRecheckRequest struct {
	ProjectID       int64                      `json:"project_id"`
	LLMConfig       LLMConfig                  `json:"llm_config"`
	EmbeddingConfig EmbeddingConfig            `json:"embedding_config"`
	Items           []ReviewChecklistItemInput `json:"items"`
	HumanHint       string                     `json:"human_hint,omitempty"`
	TargetPages     []int32                    `json:"target_pages,omitempty"`
	EnableHITL      bool                       `json:"enable_hitl"`
	MaxConcurrency  int                        `json:"max_concurrency"`
}

// ReviewResumeRequest 恢复挂起中的高危 HITL 项请求。
type ReviewResumeRequest struct {
	ProjectID          int64           `json:"project_id"`
	ItemID             int64           `json:"item_id"`
	LLMConfig          LLMConfig       `json:"llm_config"`
	EmbeddingConfig    EmbeddingConfig `json:"embedding_config"`
	Action             string          `json:"action"` // confirm / reinvestigate
	HumanHint          string          `json:"human_hint,omitempty"`
	TargetPages        []int32         `json:"target_pages,omitempty"`
	OverrideStatus     string          `json:"override_status,omitempty"`
	OverrideReason     string          `json:"override_reason,omitempty"`
	OverrideSuggestion string          `json:"override_suggestion,omitempty"`
}

// AgentTraceEventPayload LangGraph 执行过程单步轨迹事件（审标 / 一致性 / 招标洞察共用）。
type AgentTraceEventPayload struct {
	Event     string         `json:"event,omitempty"`
	Stage     string         `json:"stage,omitempty"`
	ItemID    int64          `json:"item_id,omitempty"`
	ItemTitle string         `json:"item_title,omitempty"`
	StepKey   string         `json:"step_key"`
	Node      string         `json:"node"`
	ToolName  string         `json:"tool_name,omitempty"`
	Title     string         `json:"title"`
	Status    string         `json:"status"` // running / done / warning / error
	Progress  int            `json:"progress,omitempty"`
	Detail    map[string]any `json:"detail,omitempty"`
}

// ReviewResumeResponse 恢复挂起项响应。
type ReviewResumeResponse struct {
	OK        bool                     `json:"ok"`
	ItemID    int64                    `json:"item_id"`
	ThreadID  string                   `json:"thread_id"`
	Action    string                   `json:"action"`
	Verdict   *ReviewVerdictDTO        `json:"verdict"`
	Model     string                   `json:"model"`
	LatencyMS int64                    `json:"latency_ms"`
	Traces    []AgentTraceEventPayload `json:"traces,omitempty"`
}

// ReviewConsistencyPageInput 全书一致性审查的单页输入。
type ReviewConsistencyPageInput struct {
	FileID   int64  `json:"file_id"`
	FileName string `json:"file_name"`
	PageNo   int32  `json:"page_no"`
	Content  string `json:"content"`
}

// ReviewConsistencyTableInput 投标结构化表格输入（供清单/参数逐行对表）。
type ReviewConsistencyTableInput struct {
	FileID   int64      `json:"file_id"`
	FileName string     `json:"file_name"`
	PageNo   int32      `json:"page_no"`
	Headers  []string   `json:"headers"`
	Rows     [][]string `json:"rows"`
}

// ReviewConsistencyRequest 全书一致性审查 SSE 请求。
type ReviewConsistencyRequest struct {
	ProjectID         int64                         `json:"project_id"`
	LLMConfig         LLMConfig                     `json:"llm_config"`
	EmbeddingConfig   *EmbeddingConfig              `json:"embedding_config,omitempty"`
	BidderCompanyName string                        `json:"bidder_company_name"`
	TenderBaseline    map[string]any                `json:"tender_baseline"`
	ProcurementItems  []map[string]any              `json:"procurement_items"`
	Pages             []ReviewConsistencyPageInput  `json:"pages"`
	BidTables         []ReviewConsistencyTableInput `json:"bid_tables"`
	MaxConcurrency    int                           `json:"max_concurrency"`
	ResetCheckpoint   bool                          `json:"reset_checkpoint"`
}

// ReviewConsistencyFactDTO bid-agent 推送的单条全书事实账本记录。
type ReviewConsistencyFactDTO struct {
	FactCategory    string `json:"fact_category"`
	FactKey         string `json:"fact_key"`
	RawValue        string `json:"raw_value"`
	NormalizedValue string `json:"normalized_value"`
	FileID          int64  `json:"file_id"`
	FileName        string `json:"file_name"`
	PageNo          int32  `json:"page_no"`
	Quote           string `json:"quote"`
	SectionHint     string `json:"section_hint"`
	SourceEngine    string `json:"source_engine"`
}

// ReviewConsistencyFindingDTO bid-agent 推送的单条一致性终审结论。
type ReviewConsistencyFindingDTO struct {
	ItemKey    string              `json:"item_key"`
	Status     string              `json:"status"`
	Severity   string              `json:"severity"`
	Reason     string              `json:"reason"`
	Suggestion string              `json:"suggestion"`
	Confidence string              `json:"confidence"`
	NeedsHITL  bool                `json:"needs_hitl"`
	Evidences  []ReviewEvidenceDTO `json:"evidences"`
}

func (c *clientImpl) UpsertBidPages(
	ctx context.Context,
	companyID, userID, projectID int64,
	embCfg EmbeddingConfig,
	pages []BidPageIndexItem,
) (*BidPagesUpsertResult, error) {
	if len(pages) == 0 {
		return &BidPagesUpsertResult{}, nil
	}
	body := map[string]any{
		"project_id":       projectID,
		"embedding_config": embCfg,
		"pages":            pages,
	}
	var out BidPagesUpsertResult
	if err := c.doJSON(ctx, http.MethodPost, "/v1/index/bid-pages", companyID, userID, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *clientImpl) DeleteBidPages(
	ctx context.Context,
	companyID, userID, projectID, fileID int64,
) error {
	path := fmt.Sprintf("/v1/index/bid-pages/%d", projectID)
	if fileID > 0 {
		path = fmt.Sprintf("%s?file_id=%d", path, fileID)
	}
	return c.doJSON(ctx, http.MethodDelete, path, companyID, userID, nil, nil)
}

func (c *clientImpl) DeleteReviewCheckpoints(
	ctx context.Context,
	companyID, userID, projectID, itemID int64,
) error {
	if projectID <= 0 {
		return nil
	}
	path := fmt.Sprintf("/v1/review/projects/%d/checkpoints", projectID)
	if itemID > 0 {
		path = fmt.Sprintf("%s?item_id=%d", path, itemID)
	}
	return c.doJSON(ctx, http.MethodDelete, path, companyID, userID, nil, nil)
}

func (c *clientImpl) DeleteConsistencyCheckpoint(
	ctx context.Context,
	companyID, userID, projectID int64,
) error {
	if projectID <= 0 {
		return nil
	}
	path := fmt.Sprintf("/v1/review/projects/%d/checkpoints?scope=consistency", projectID)
	return c.doJSON(ctx, http.MethodDelete, path, companyID, userID, nil, nil)
}

func (c *clientImpl) RunReviewStream(
	ctx context.Context,
	companyID, userID int64,
	req ReviewRunRequest,
	onEvent func(SSEEvent) error,
) error {
	if req.MaxConcurrency <= 0 {
		req.MaxConcurrency = 4
	}
	return c.PostSSE(ctx, "/v1/review/run", companyID, userID, req, onEvent)
}

func (c *clientImpl) RunConsistencyStream(
	ctx context.Context,
	companyID, userID int64,
	req ReviewConsistencyRequest,
	onEvent func(SSEEvent) error,
) error {
	if req.MaxConcurrency <= 0 {
		req.MaxConcurrency = 4
	}
	return c.PostSSE(ctx, "/v1/review/consistency", companyID, userID, req, onEvent)
}

func (c *clientImpl) RecheckReview(
	ctx context.Context,
	companyID, userID int64,
	req ReviewRecheckRequest,
) ([]ReviewItemEventPayload, error) {
	if req.MaxConcurrency <= 0 {
		req.MaxConcurrency = 4
	}
	var resp struct {
		OK      bool                     `json:"ok"`
		Results []ReviewItemEventPayload `json:"results"`
	}
	// 按维度整批复检可能包含几十条检查项，复用无硬超时的长连接 client，由调用方 ctx 精确控制超时
	if err := c.doJSONWithClient(c.sseClient, ctx, http.MethodPost, "/v1/review/recheck", companyID, userID, req, &resp); err != nil {
		return nil, err
	}
	return resp.Results, nil
}

func (c *clientImpl) ResumeReview(
	ctx context.Context,
	companyID, userID int64,
	req ReviewResumeRequest,
) (*ReviewResumeResponse, error) {
	var resp ReviewResumeResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/review/resume", companyID, userID, req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}
