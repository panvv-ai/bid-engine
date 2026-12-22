package agentclient

import (
	"context"
	"net/http"
)

// TenderInsightEvidence 洞察整编的原文证据（块 ID 与页码由 Go 侧二次校验）。
type TenderInsightEvidence struct {
	BlockID int64  `json:"block_id"`
	PageNo  int32  `json:"page_no"`
	Quote   string `json:"quote"`
}

// TenderInsightField 推送给 bid-agent 的字段快照。
type TenderInsightField struct {
	FieldKey      string                  `json:"field_key"`
	DisplayName   string                  `json:"display_name"`
	CategoryKey   string                  `json:"category_key"`
	ValueType     string                  `json:"value_type"`
	Origin        string                  `json:"origin"`
	ExtractStatus string                  `json:"extract_status"`
	DisplayValue  string                  `json:"display_value"`
	Normalized    map[string]any          `json:"normalized"`
	Evidence      []TenderInsightEvidence `json:"evidence"`
}

// TenderInsightClause 推送给 bid-agent 的条款快照。
type TenderInsightClause struct {
	ID           int64                   `json:"id"`
	Title        string                  `json:"title"`
	Content      string                  `json:"content"`
	Importance   string                  `json:"importance"`
	ChapterTitle string                  `json:"chapter_title"`
	Evidence     []TenderInsightEvidence `json:"evidence"`
}

// TenderInsightDraftRisk 摘要阶段产出的风险/待确认草稿。
type TenderInsightDraftRisk struct {
	Text  string `json:"text"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

// TenderInsightLimits 精选结果数量上限。
type TenderInsightLimits struct {
	MustRisks  int `json:"must_risks"`
	WatchRisks int `json:"watch_risks"`
	Confirms   int `json:"confirms"`
	MaxVerify  int `json:"max_verify"`
}

// TenderInsightRunRequest POST /v1/tender-insight/run 请求体。
type TenderInsightRunRequest struct {
	ProjectID       int64                    `json:"project_id"`
	RunID           int64                    `json:"run_id"`
	LLMConfig       LLMConfig                `json:"llm_config"`
	EmbeddingConfig *EmbeddingConfig         `json:"embedding_config,omitempty"`
	ProjectName     string                   `json:"project_name"`
	Overview        string                   `json:"overview"`
	Fields          []TenderInsightField     `json:"fields"`
	Clauses         []TenderInsightClause    `json:"clauses"`
	DraftRisks      []TenderInsightDraftRisk `json:"draft_risks"`
	Limits          TenderInsightLimits      `json:"limits"`
	MaxConcurrency  int                      `json:"max_concurrency"`
}

// TenderInsightItem bid-agent 返回的单条精选风险/待确认事项。
type TenderInsightItem struct {
	Kind            string                  `json:"kind"`
	Label           string                  `json:"label"`
	Title           string                  `json:"title"`
	Text            string                  `json:"text"`
	Impact          string                  `json:"impact"`
	Action          string                  `json:"action"`
	ClarifyQuestion string                  `json:"clarify_question"`
	Severity        string                  `json:"severity"`
	Source          string                  `json:"source"`
	ClauseIDs       []int64                 `json:"clause_ids"`
	FieldKeys       []string                `json:"field_keys"`
	Evidence        []TenderInsightEvidence `json:"evidence"`
}

// TenderInsightStats 整编过程统计。
type TenderInsightStats struct {
	CandidateCount int `json:"candidate_count"`
	VerifiedCount  int `json:"verified_count"`
	DroppedCount   int `json:"dropped_count"`
	CurateRounds   int `json:"curate_rounds"`
}

// TenderInsightRunResponse POST /v1/tender-insight/run 响应体。
type TenderInsightRunResponse struct {
	Mode      string              `json:"mode"`
	Risks     []TenderInsightItem `json:"risks"`
	Confirms  []TenderInsightItem `json:"confirms"`
	Stats     TenderInsightStats  `json:"stats"`
	Model     string              `json:"model"`
	LatencyMS int64               `json:"latency_ms"`
}

// RunTenderInsight 调用 bid-agent 洞察整编图。整编耗时可达数分钟，使用无固定超时的长连接客户端，
// 由调用方 ctx 控制超时与取消。
func (c *clientImpl) RunTenderInsight(ctx context.Context, companyID, userID int64, req TenderInsightRunRequest) (*TenderInsightRunResponse, error) {
	var out TenderInsightRunResponse
	if err := c.doJSONWithClient(c.sseClient, ctx, http.MethodPost, "/v1/tender-insight/run", companyID, userID, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RunTenderInsightStream 调用 bid-agent 洞察整编 SSE 流式接口，实时推送 agent_trace 与最终 result。
func (c *clientImpl) RunTenderInsightStream(ctx context.Context, companyID, userID int64, req TenderInsightRunRequest, onEvent func(SSEEvent) error) error {
	return c.PostSSE(ctx, "/v1/tender-insight/run-stream", companyID, userID, req, onEvent)
}
