package agentclient

import (
	"context"
	"net/http"
)

// ================================================================
// 标书蓝图规划与对话式微调（BlueprintGraph）契约（/v1/blueprint/*）
// ================================================================

type BlueprintFieldInput struct {
	FieldKey    string  `json:"field_key"`
	DisplayName string  `json:"display_name"`
	Value       string  `json:"value"`
	EvidenceIDs []int64 `json:"evidence_ids"`
}

type BlueprintScoringRowInput struct {
	ScoreID      string  `json:"score_id"`
	Index        string  `json:"index"`
	Item         string  `json:"item"`
	Score        string  `json:"score"`
	ScoreNumeric float64 `json:"score_numeric"`
	Standard     string  `json:"standard"`
	Response     string  `json:"response"`
}

type BlueprintChapterInput struct {
	ID          int64  `json:"id"`
	ChapterType string `json:"chapter_type"`
	Title       string `json:"title"`
	PageStart   int32  `json:"page_start"`
	PageEnd     int32  `json:"page_end"`
	Summary     string `json:"summary"`
}

type BlueprintClauseInput struct {
	ID           int64   `json:"id"`
	ChapterID    int64   `json:"chapter_id"`
	ChapterTitle string  `json:"chapter_title"`
	Title        string  `json:"title"`
	Content      string  `json:"content"`
	Importance   string  `json:"importance"`
	EvidenceIDs  []int64 `json:"evidence_ids"`
}

type BlueprintTextBlockInput struct {
	BlockID      int64  `json:"block_id"`
	ChapterID    int64  `json:"chapter_id"`
	ChapterTitle string `json:"chapter_title"`
	ChapterType  string `json:"chapter_type"`
	PageNo       int32  `json:"page_no"`
	BlockType    string `json:"block_type"`
	Content      string `json:"content"`
}

type BlueprintScoringRef struct {
	ScoreID         string  `json:"score_id"`
	Item            string  `json:"item"`
	Score           string  `json:"score"`
	ScoreNumeric    float64 `json:"score_numeric"`
	CriteriaExcerpt string  `json:"criteria_excerpt"`
}

type BlueprintRequiredMaterial struct {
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

type BlueprintTenderBlockRef struct {
	BlockID int64  `json:"block_id"`
	PageNo  int32  `json:"page_no"`
	Quote   string `json:"quote"`
}

type BlueprintNodeSpecOutput struct {
	ChapterType        string                      `json:"chapter_type"`
	ScoringRefs        []BlueprintScoringRef       `json:"scoring_refs"`
	ScoreWeight        float64                     `json:"score_weight"`
	RequiredMaterials  []BlueprintRequiredMaterial `json:"required_materials"`
	FormatTemplateText string                      `json:"format_template_text"`
	WritingGuidance    string                      `json:"writing_guidance"`
	SuggestedWords     int32                       `json:"suggested_words"`
	TenderBlockRefs    []BlueprintTenderBlockRef   `json:"tender_block_refs"`
}

type BlueprintNodeOutput struct {
	NodeKey        string                  `json:"node_key"`
	ParentKey      string                  `json:"parent_key"`
	Title          string                  `json:"title"`
	Level          int32                   `json:"level"`
	SortOrder      int32                   `json:"sort_order"`
	NodeSource     string                  `json:"node_source"`
	IsRequiredFile bool                    `json:"is_required_file"`
	IsLocked       bool                    `json:"is_locked"`
	ClauseIDs      []int64                 `json:"clause_ids"`
	EvidenceIDs    []int64                 `json:"evidence_ids"`
	MaterialIDs    []int64                 `json:"material_ids"`
	Spec           BlueprintNodeSpecOutput `json:"spec"`
}

type BlueprintScoringMatrixItem struct {
	ScoreID      string   `json:"score_id"`
	Item         string   `json:"item"`
	Score        string   `json:"score"`
	ScoreNumeric float64  `json:"score_numeric"`
	Covered      bool     `json:"covered"`
	NodeKeys     []string `json:"node_keys"`
	NodeTitles   []string `json:"node_titles"`
}

type BlueprintMissingMaterialSummary struct {
	Name         string `json:"name"`
	MaterialType string `json:"material_type"`
	Mandatory    bool   `json:"mandatory"`
	NodeKey      string `json:"node_key"`
	NodeTitle    string `json:"node_title"`
}

type BlueprintCoverageReport struct {
	ScoringTotal             int                               `json:"scoring_total"`
	ScoringCovered           int                               `json:"scoring_covered"`
	ScoringCoveragePct       int                               `json:"scoring_coverage_pct"`
	UncoveredScoringItems    []string                          `json:"uncovered_scoring_items"`
	ScoringMatrix            []BlueprintScoringMatrixItem      `json:"scoring_matrix"`
	MandatoryTotal           int                               `json:"mandatory_total"`
	MandatoryCovered         int                               `json:"mandatory_covered"`
	UncoveredMandatoryItems  []string                          `json:"uncovered_mandatory_items"`
	FormatTemplatesExtracted int                               `json:"format_templates_extracted"`
	MaterialsTotal           int                               `json:"materials_total"`
	MaterialsReady           int                               `json:"materials_ready"`
	MaterialsMissing         int                               `json:"materials_missing"`
	MissingMaterialsSummary  []BlueprintMissingMaterialSummary `json:"missing_materials_summary"`
}

type BlueprintGenerateRequest struct {
	ProjectID        int64                      `json:"project_id"`
	RunID            int64                      `json:"run_id"`
	GenerationID     int64                      `json:"generation_id"`
	ThreadID         string                     `json:"thread_id,omitempty"`
	ProjectName      string                     `json:"project_name"`
	DocumentTitle    string                     `json:"document_title"`
	SummaryOverview  string                     `json:"summary_overview"`
	SummaryKeyPoints []string                   `json:"summary_key_points"`
	Fields           []BlueprintFieldInput      `json:"fields"`
	ScoringRows      []BlueprintScoringRowInput `json:"scoring_rows"`
	Chapters         []BlueprintChapterInput    `json:"chapters"`
	Clauses          []BlueprintClauseInput     `json:"clauses"`
	SubmissionBlocks []BlueprintTextBlockInput  `json:"submission_blocks"`
	LLMConfig        LLMConfig                  `json:"llm_config"`
	EmbeddingConfig  *EmbeddingConfig           `json:"embedding_config,omitempty"`
}

type BlueprintRefineRequest struct {
	ProjectID       int64                      `json:"project_id"`
	RunID           int64                      `json:"run_id"`
	GenerationID    int64                      `json:"generation_id"`
	ThreadID        string                     `json:"thread_id"`
	Instruction     string                     `json:"instruction"`
	CurrentNodes    []BlueprintNodeOutput      `json:"current_nodes"`
	ProjectName     string                     `json:"project_name"`
	DocumentTitle   string                     `json:"document_title"`
	ScoringRows     []BlueprintScoringRowInput `json:"scoring_rows"`
	Clauses         []BlueprintClauseInput     `json:"clauses"`
	LLMConfig       LLMConfig                  `json:"llm_config"`
	EmbeddingConfig *EmbeddingConfig           `json:"embedding_config,omitempty"`
}

type BlueprintUndoRequest struct {
	ProjectID    int64  `json:"project_id"`
	GenerationID int64  `json:"generation_id"`
	ThreadID     string `json:"thread_id"`
}

type BlueprintResultResponse struct {
	ThreadID       string                  `json:"thread_id"`
	Nodes          []BlueprintNodeOutput   `json:"nodes"`
	CoverageReport BlueprintCoverageReport `json:"coverage_report"`
	Warnings       []string                `json:"warnings"`
	CanUndo        bool                    `json:"can_undo"`
	HistoryDepth   int                     `json:"history_depth"`
	RefineSummary  string                  `json:"refine_summary"`
	Model          string                  `json:"model"`
	LatencyMS      int64                   `json:"latency_ms"`
}

func (c *clientImpl) RunBlueprintGenerateStream(
	ctx context.Context,
	companyID, userID int64,
	req BlueprintGenerateRequest,
	onEvent func(SSEEvent) error,
) error {
	return c.PostSSE(ctx, "/v1/blueprint/generate-stream", companyID, userID, req, onEvent)
}

func (c *clientImpl) RunBlueprintRefineStream(
	ctx context.Context,
	companyID, userID int64,
	req BlueprintRefineRequest,
	onEvent func(SSEEvent) error,
) error {
	return c.PostSSE(ctx, "/v1/blueprint/refine-stream", companyID, userID, req, onEvent)
}

func (c *clientImpl) UndoBlueprintRefine(
	ctx context.Context,
	companyID, userID int64,
	req BlueprintUndoRequest,
) (*BlueprintResultResponse, error) {
	var out BlueprintResultResponse
	if err := c.doJSONWithClient(c.httpClient, ctx, http.MethodPost, "/v1/blueprint/undo", companyID, userID, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
