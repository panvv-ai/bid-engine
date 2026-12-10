package agentclient

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// ================================================================
// Stage 2: 招标块向量索引（idx_tender_blocks）& 评标/问标（bid-ask）契约
// ================================================================

// TenderBlockIndexItem 推送至 idx_tender_blocks 的单条记录。
type TenderBlockIndexItem struct {
	BlockID      int64  `json:"block_id"`
	RunID        int64  `json:"run_id"`
	ChapterTitle string `json:"chapter_title"`
	PageNo       int32  `json:"page_no"`
	BlockType    string `json:"block_type"` // text / clause / risk
	Importance   string `json:"importance"`
	Content      string `json:"content"`
}

// TenderBlocksUpsertResult 招标块索引写入结果。
type TenderBlocksUpsertResult struct {
	Upserted     int `json:"upserted"`
	Embedded     int `json:"embedded"`
	EmbeddingDim int `json:"embedding_dim"`
}

// TenderBlocksStatus 项目招标块索引状态。
type TenderBlocksStatus struct {
	Indexed  bool  `json:"indexed"`
	Count    int   `json:"count"`
	Embedded int   `json:"embedded"`
	RunID    int64 `json:"run_id"`
}

// AskChatRequest 问标对话请求。
type AskChatRequest struct {
	SessionID       string           `json:"session_id"`
	ScopeType       string           `json:"scope_type"` // intel / analysis / global
	ScopeID         int64            `json:"scope_id"`
	Message         string           `json:"message"`
	Mode            string           `json:"mode,omitempty"` // auto / go_nogo / doc_qa / workspace_action
	LLMConfig       LLMConfig        `json:"llm_config"`
	EmbeddingConfig *EmbeddingConfig `json:"embedding_config,omitempty"`
}

// AskResumeRequest 写操作二次确认恢复请求。
type AskResumeRequest struct {
	SessionID       string           `json:"session_id"`
	Approved        bool             `json:"approved"`
	EditedArgs      map[string]any   `json:"edited_args,omitempty"`
	LLMConfig       LLMConfig        `json:"llm_config"`
	EmbeddingConfig *EmbeddingConfig `json:"embedding_config,omitempty"`
}

// AskCitationDTO 单条引用定位标签。
type AskCitationDTO struct {
	RefID      string         `json:"ref_id"`
	SourceType string         `json:"source_type"`
	TargetID   int64          `json:"target_id"`
	PageNo     *int32         `json:"page_no,omitempty"`
	Title      string         `json:"title"`
	Snippet    string         `json:"snippet"`
	Meta       map[string]any `json:"meta,omitempty"`
}

// AskPendingActionDTO 挂起中的写操作确认卡片。
type AskPendingActionDTO struct {
	ToolCallID string         `json:"tool_call_id"`
	ToolName   string         `json:"tool_name"`
	Title      string         `json:"title"`
	Summary    string         `json:"summary"`
	Args       map[string]any `json:"args"`
}

// AskMessageDTO 单条历史消息。
type AskMessageDTO struct {
	ID        string           `json:"id"`
	Role      string           `json:"role"`
	Content   string           `json:"content"`
	Citations []AskCitationDTO `json:"citations,omitempty"`
}

// AskSessionMessagesResp 会话历史消息与挂起确认态。
type AskSessionMessagesResp struct {
	OK             bool                 `json:"ok"`
	SessionID      string               `json:"session_id"`
	Messages       []AskMessageDTO      `json:"messages"`
	PendingAction  *AskPendingActionDTO `json:"pending_action"`
	RunningSummary string               `json:"running_summary"`
}

// AskMemoryItem 用户/公司长期投标偏好或拒投红线。
type AskMemoryItem struct {
	Key           string `json:"key"`
	Category      string `json:"category"`
	CategoryLabel string `json:"category_label"`
	Content       string `json:"content"`
	UpdatedAt     string `json:"updated_at"`
}

// AskMemoryUpsertRequest 新增或更新长期记忆请求。
type AskMemoryUpsertRequest struct {
	Key      string `json:"key,omitempty"`
	Category string `json:"category"`
	Content  string `json:"content"`
}

func (c *clientImpl) UpsertTenderBlocks(
	ctx context.Context,
	companyID, userID, projectID, runID int64,
	embCfg *EmbeddingConfig,
	blocks []TenderBlockIndexItem,
	replaceProject bool,
) (*TenderBlocksUpsertResult, error) {
	if len(blocks) == 0 && !replaceProject {
		return &TenderBlocksUpsertResult{}, nil
	}
	body := map[string]any{
		"project_id":      projectID,
		"run_id":          runID,
		"replace_project": replaceProject,
		"blocks":          blocks,
	}
	if embCfg != nil {
		body["embedding_config"] = embCfg
	}
	var out TenderBlocksUpsertResult
	if err := c.doJSON(ctx, http.MethodPost, "/v1/index/tender-blocks", companyID, userID, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *clientImpl) DeleteTenderBlocks(
	ctx context.Context,
	companyID, userID, projectID int64,
	blockType string,
) error {
	path := fmt.Sprintf("/v1/index/tender-blocks/%d", projectID)
	if blockType != "" {
		path = fmt.Sprintf("%s?block_type=%s", path, url.QueryEscape(blockType))
	}
	return c.doJSON(ctx, http.MethodDelete, path, companyID, userID, nil, nil)
}

func (c *clientImpl) GetTenderBlocksStatus(
	ctx context.Context,
	companyID, userID, projectID int64,
) (*TenderBlocksStatus, error) {
	path := fmt.Sprintf("/v1/index/tender-blocks/%d/status", projectID)
	var out TenderBlocksStatus
	if err := c.doJSON(ctx, http.MethodGet, path, companyID, userID, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *clientImpl) AskChatStream(
	ctx context.Context,
	companyID, userID int64,
	req AskChatRequest,
	onEvent func(SSEEvent) error,
) error {
	return c.PostSSE(ctx, "/v1/ask/chat", companyID, userID, req, onEvent)
}

func (c *clientImpl) AskResumeStream(
	ctx context.Context,
	companyID, userID int64,
	req AskResumeRequest,
	onEvent func(SSEEvent) error,
) error {
	return c.PostSSE(ctx, "/v1/ask/resume", companyID, userID, req, onEvent)
}

func (c *clientImpl) GetAskSessionMessages(
	ctx context.Context,
	companyID, userID int64,
	sessionID string,
) (*AskSessionMessagesResp, error) {
	path := fmt.Sprintf("/v1/ask/sessions/%s/messages", url.PathEscape(sessionID))
	var out AskSessionMessagesResp
	if err := c.doJSON(ctx, http.MethodGet, path, companyID, userID, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *clientImpl) DeleteAskSession(
	ctx context.Context,
	companyID, userID int64,
	sessionID string,
) error {
	path := fmt.Sprintf("/v1/ask/sessions/%s", url.PathEscape(sessionID))
	return c.doJSON(ctx, http.MethodDelete, path, companyID, userID, nil, nil)
}

// AskSessionRef 用于跨用户批量清理问标会话的 Checkpointer 状态。
type AskSessionRef struct {
	UserID    int64  `json:"user_id"`
	SessionID string `json:"session_id"`
}

func (c *clientImpl) BatchDeleteAskSessions(
	ctx context.Context,
	companyID, userID int64,
	sessions []AskSessionRef,
) error {
	if len(sessions) == 0 {
		return nil
	}
	const batchSize = 500
	for start := 0; start < len(sessions); start += batchSize {
		end := start + batchSize
		if end > len(sessions) {
			end = len(sessions)
		}
		body := map[string]any{"sessions": sessions[start:end]}
		if err := c.doJSON(ctx, http.MethodPost, "/v1/ask/sessions/batch-delete", companyID, userID, body, nil); err != nil {
			return err
		}
	}
	return nil
}

func (c *clientImpl) ListAskMemories(
	ctx context.Context,
	companyID, userID int64,
) ([]AskMemoryItem, error) {
	var resp struct {
		OK    bool            `json:"ok"`
		Items []AskMemoryItem `json:"items"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/v1/ask/memories", companyID, userID, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Items, nil
}

func (c *clientImpl) UpsertAskMemory(
	ctx context.Context,
	companyID, userID int64,
	req AskMemoryUpsertRequest,
) (*AskMemoryItem, error) {
	var resp struct {
		OK   bool          `json:"ok"`
		Item AskMemoryItem `json:"item"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/v1/ask/memories", companyID, userID, req, &resp); err != nil {
		return nil, err
	}
	return &resp.Item, nil
}

func (c *clientImpl) DeleteAskMemory(
	ctx context.Context,
	companyID, userID int64,
	key string,
) error {
	path := fmt.Sprintf("/v1/ask/memories/%s", url.PathEscape(key))
	return c.doJSON(ctx, http.MethodDelete, path, companyID, userID, nil, nil)
}
