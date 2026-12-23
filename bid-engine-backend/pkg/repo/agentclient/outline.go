package agentclient

import (
	"context"
	"net/http"
)

// ================================================================
// 模板大纲解析升级 & 空白/模板对话式大纲规划（/v1/outline/*）
// ================================================================

type OutlineRequiredMaterial struct {
	NeedID             string   `json:"need_id"`
	Name               string   `json:"name"`
	MaterialType       string   `json:"material_type"`
	Description        string   `json:"description"`
	Mandatory          bool     `json:"mandatory"`
	Query              string   `json:"query"`
	Readiness          string   `json:"readiness"`
	MatchedMaterialIDs []int64  `json:"matched_material_ids"`
	MatchedNames       []string `json:"matched_names"`
}

type OutlineNodeOutput struct {
	NodeKey            string                    `json:"node_key"`
	ParentKey          string                    `json:"parent_key"`
	Title              string                    `json:"title"`
	Level              int32                     `json:"level"`
	SortOrder          int32                     `json:"sort_order"`
	IsRequiredFile     bool                      `json:"is_required_file"`
	IsAiSuggested      bool                      `json:"is_ai_suggested"`
	ChapterType        string                    `json:"chapter_type"`
	WritingGuidance    string                    `json:"writing_guidance"`
	SuggestedWords     int32                     `json:"suggested_words"`
	FormatTemplateText string                    `json:"format_template_text"`
	RequiredMaterials  []OutlineRequiredMaterial `json:"required_materials"`
	MaterialIDs        []int64                   `json:"material_ids"`
}

type OutlineSummary struct {
	TotalNodes          int    `json:"total_nodes"`
	RequiredCount       int    `json:"required_count"`
	AiSuggestedCount    int    `json:"ai_suggested_count"`
	FormatTemplateCount int    `json:"format_template_count"`
	MaterialsTotal      int    `json:"materials_total"`
	MaterialsReady      int    `json:"materials_ready"`
	MaterialsMissing    int    `json:"materials_missing"`
	Model               string `json:"model"`
	InputTokens         int    `json:"input_tokens"`
	OutputTokens        int    `json:"output_tokens"`
	ElapsedMS           int64  `json:"elapsed_ms"`
	LangfuseTraceURL    string `json:"langfuse_trace_url"`
}

type TemplateHeadingInput struct {
	Title string `json:"title"`
	Level int32  `json:"level"`
	Label string `json:"label"`
}

type TemplateOutlineParseRequest struct {
	ProjectID        int64                  `json:"project_id"`
	ProjectName      string                 `json:"project_name"`
	TemplateFileName string                 `json:"template_file_name"`
	Headings         []TemplateHeadingInput `json:"headings"`
	DocExcerpt       string                 `json:"doc_excerpt"`
	LLMConfig        LLMConfig              `json:"llm_config"`
	EmbeddingConfig  *EmbeddingConfig       `json:"embedding_config,omitempty"`
}

type TemplateOutlineParseResponse struct {
	Nodes    []OutlineNodeOutput `json:"nodes"`
	Summary  OutlineSummary      `json:"summary"`
	Traces   []map[string]any    `json:"traces"`
	Warnings []string            `json:"warnings"`
}

type CurrentOutlineNodeInput struct {
	ID                 int64  `json:"id"`
	ParentID           int64  `json:"parent_id"`
	Title              string `json:"title"`
	Level              int32  `json:"level"`
	SortOrder          int32  `json:"sort_order"`
	IsRequiredFile     bool   `json:"is_required_file"`
	IsAiSuggested      bool   `json:"is_ai_suggested"`
	ChapterType        string `json:"chapter_type"`
	WritingGuidance    string `json:"writing_guidance"`
	FormatTemplateText string `json:"format_template_text"`
}

type OutlineChatRequest struct {
	ProjectID       int64                     `json:"project_id"`
	ProjectName     string                    `json:"project_name"`
	CreateType      string                    `json:"create_type"`
	UserMessage     string                    `json:"user_message"`
	CurrentOutline  []CurrentOutlineNodeInput `json:"current_outline"`
	LLMConfig       LLMConfig                 `json:"llm_config"`
	EmbeddingConfig *EmbeddingConfig          `json:"embedding_config,omitempty"`
}

type OutlineChatResult struct {
	ThreadID       string              `json:"thread_id"`
	AssistantReply string              `json:"assistant_reply"`
	Nodes          []OutlineNodeOutput `json:"nodes"`
	Summary        OutlineSummary      `json:"summary"`
	Traces         []map[string]any    `json:"traces"`
}

func (c *clientImpl) ParseTemplateOutline(
	ctx context.Context,
	companyID, userID int64,
	req TemplateOutlineParseRequest,
) (*TemplateOutlineParseResponse, error) {
	var out TemplateOutlineParseResponse
	if err := c.doJSONWithClient(c.httpClient, ctx, http.MethodPost, "/v1/outline/template-parse", companyID, userID, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *clientImpl) RunOutlineChatStream(
	ctx context.Context,
	companyID, userID int64,
	req OutlineChatRequest,
	onEvent func(SSEEvent) error,
) error {
	return c.PostSSE(ctx, "/v1/outline/chat/stream", companyID, userID, req, onEvent)
}
