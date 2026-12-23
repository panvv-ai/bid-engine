package agentclient

import (
	"context"
	"fmt"
	"net/http"
)

// ================================================================
// Stage 3: 写标模块（bidgen）父子图契约（/v1/bidgen/*）
// ================================================================

// BidGenGlobalFactInput 透传给 bid-agent 的项目关键事实（F1..Fn）。
type BidGenGlobalFactInput struct {
	Ref   string `json:"ref"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

// BidGenScoringRowInput 透传给 bid-agent 的全量评分标准行（S1..Sn）。
type BidGenScoringRowInput struct {
	Ref      string `json:"ref"`
	Index    string `json:"index"`
	Item     string `json:"item"`
	Score    string `json:"score"`
	Standard string `json:"standard"`
	Response string `json:"response"`
}

// BidGenOutlineNodeInput 待生成大纲章节输入。
type BidGenOutlineNodeInput struct {
	ID                  int64            `json:"id"`
	ParentID            int64            `json:"parent_id"`
	Level               int32            `json:"level"`
	Title               string           `json:"title"`
	TargetWords         int              `json:"target_words"`
	Children            []string         `json:"children"`
	ClauseIDs           []int64          `json:"clause_ids,omitempty"`
	BoundClauses        []map[string]any `json:"bound_clauses,omitempty"`
	ExistingContent     string           `json:"existing_content,omitempty"`
	IsRequiredFile      bool             `json:"is_required_file"`
	ChapterType         string           `json:"chapter_type,omitempty"`
	PreboundScoringRefs []string         `json:"prebound_scoring_refs,omitempty"`
	ScoreWeight         float64          `json:"score_weight,omitempty"`
	FormatTemplateText  string           `json:"format_template_text,omitempty"`
	WritingGuidance     string           `json:"writing_guidance,omitempty"`
	PreboundMaterials   []map[string]any `json:"prebound_materials,omitempty"`
}

// BidGenClaimRecord 跨章核心承诺口径。
type BidGenClaimRecord struct {
	OutlineID    int64  `json:"outline_id"`
	ChapterTitle string `json:"chapter_title"`
	Category     string `json:"category"`
	Statement    string `json:"statement"`
}

// BidGenRunRequest 启动/断点续跑写标父图请求。
type BidGenRunRequest struct {
	ProjectID              int64                    `json:"project_id"`
	TaskID                 int64                    `json:"task_id"`
	TenderProjectID        int64                    `json:"tender_project_id"`
	ProjectName            string                   `json:"project_name"`
	GlobalContext          string                   `json:"global_context"`
	LengthTier             string                   `json:"length_tier"`
	GenMode                string                   `json:"gen_mode"`
	Instruction            string                   `json:"instruction"`
	IsAnonymous            bool                     `json:"is_anonymous"`
	CompanyForbiddenTerms  []string                 `json:"company_forbidden_terms"`
	GlobalFacts            []BidGenGlobalFactInput  `json:"global_facts"`
	AllScoringRows         []BidGenScoringRowInput  `json:"all_scoring_rows"`
	TargetOutlines         []BidGenOutlineNodeInput `json:"target_outlines"`
	AllTitles              []string                 `json:"all_titles"`
	EnableSpecHitl         bool                     `json:"enable_spec_hitl"`
	InitialClaims          []BidGenClaimRecord      `json:"initial_claims,omitempty"`
	ReuseClaimsFromProject bool                     `json:"reuse_claims_from_project"`
	WriterLLMConfig        LLMConfig                `json:"writer_llm_config"`
	PlannerCriticLLMConfig *LLMConfig               `json:"planner_critic_llm_config,omitempty"`
	EmbeddingConfig        *EmbeddingConfig         `json:"embedding_config,omitempty"`
}

// BidGenMaterialSelector 跨素材表复合定位键（区分 qualification / performance / template）。
type BidGenMaterialSelector struct {
	MaterialType string `json:"material_type"`
	MaterialID   int64  `json:"material_id"`
}

// BidGenGapResolutionInput 单项缺失素材的处置决策。
type BidGenGapResolutionInput struct {
	NeedID          string `json:"need_id"`
	NeedKey         string `json:"need_key"`
	Name            string `json:"name,omitempty"`
	Reason          string `json:"reason,omitempty"`
	Necessity       string `json:"necessity,omitempty"`
	Action          string `json:"action"` // bind_material | placeholder
	MaterialType    string `json:"material_type,omitempty"`
	MaterialID      int64  `json:"material_id,omitempty"`
	ForcePlaceImage bool   `json:"force_place_image,omitempty"`
}

// BidGenPlaceholderCard 用户选择“预留待补占位”的素材卡片元数据。
type BidGenPlaceholderCard struct {
	PlaceholderID string `json:"placeholder_id"`
	NeedID        string `json:"need_id"`
	NeedKey       string `json:"need_key"`
	Name          string `json:"name"`
	MaterialType  string `json:"material_type"`
	Reason        string `json:"reason"`
	Necessity     string `json:"necessity"`
	NeedImage     bool   `json:"need_image"`
}

// BidGenResumeRequest 恢复 spec_gate / 缺素材暂停挂起章节请求。
type BidGenResumeRequest struct {
	ProjectID              int64                      `json:"project_id"`
	TaskID                 int64                      `json:"task_id"`
	OutlineID              int64                      `json:"outline_id"`
	ThreadID               string                     `json:"thread_id,omitempty"`
	Action                 string                     `json:"action,omitempty"` // resolve | recheck_materials
	Approved               bool                       `json:"approved"`
	Points                 []map[string]any           `json:"points,omitempty"`
	SelectedMaterialIDs    []int64                    `json:"selected_material_ids,omitempty"`
	SelectedMaterials      []BidGenMaterialSelector   `json:"selected_materials,omitempty"`
	GapResolutions         []BidGenGapResolutionInput `json:"gap_resolutions,omitempty"`
	AutoPlaceholderAll     bool                       `json:"auto_placeholder_all,omitempty"`
	ExtraInstruction       string                     `json:"extra_instruction,omitempty"`
	WriterLLMConfig        LLMConfig                  `json:"writer_llm_config"`
	PlannerCriticLLMConfig *LLMConfig                 `json:"planner_critic_llm_config,omitempty"`
	EmbeddingConfig        *EmbeddingConfig           `json:"embedding_config,omitempty"`
}

// BidGenMaterialImageMeta bid-agent 返回的素材图片元数据。
type BidGenMaterialImageMeta struct {
	ImageID     int64  `json:"image_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ObjectKey   string `json:"object_key"`
}

// BidGenMaterialCard bid-agent 检索到的素材卡片（M1..Mn）。
type BidGenMaterialCard struct {
	Ref            string                    `json:"ref"`
	MaterialID     int64                     `json:"material_id"`
	MaterialType   string                    `json:"material_type"`
	Name           string                    `json:"name"`
	Description    string                    `json:"description"`
	OCRText        string                    `json:"ocr_text"`
	StructuredJSON map[string]any            `json:"structured_json"`
	ValidTo        *string                   `json:"valid_to"`
	ContractAmount *float64                  `json:"contract_amount"`
	Labels         []string                  `json:"labels"`
	HasImages      bool                      `json:"has_images"`
	ImageMeta      []BidGenMaterialImageMeta `json:"image_meta"`
}

// BidGenChapterFinalPayload bid-agent 内部发出的单章定稿事件，由 Go 渲染 ProseMirror 并落库。
type BidGenChapterFinalPayload struct {
	OutlineID           int64                   `json:"outlineId"`
	Title               string                  `json:"title"`
	Content             string                  `json:"content"`
	Spec                map[string]any          `json:"spec"`
	Materials           []BidGenMaterialCard    `json:"materials"`
	MustPlaceFigureRefs []string                `json:"must_place_figure_refs"`
	AlreadyPlacedRefs   []string                `json:"already_placed_refs"`
	Placeholders        []BidGenPlaceholderCard `json:"placeholders"`
	ScoringRefs         []string                `json:"scoring_refs"`
	Coverage            []map[string]any        `json:"coverage"`
	CriticIssues        []map[string]any        `json:"critic_issues"`
	RevisionCount       int                     `json:"revision_count"`
	NewClaims           []BidGenClaimRecord     `json:"new_claims"`
	Model               string                  `json:"model"`
}

func (c *clientImpl) RunBidGenStream(
	ctx context.Context,
	companyID, userID int64,
	req BidGenRunRequest,
	onEvent func(SSEEvent) error,
) error {
	return c.PostSSE(ctx, "/v1/bidgen/run", companyID, userID, req, onEvent)
}

func (c *clientImpl) ResumeBidGenStream(
	ctx context.Context,
	companyID, userID int64,
	req BidGenResumeRequest,
	onEvent func(SSEEvent) error,
) error {
	return c.PostSSE(ctx, "/v1/bidgen/resume", companyID, userID, req, onEvent)
}

func (c *clientImpl) DeleteBidGenProjectState(
	ctx context.Context,
	companyID, userID, projectID int64,
) error {
	if projectID <= 0 {
		return nil
	}
	path := fmt.Sprintf("/v1/bidgen/projects/%d", projectID)
	return c.doJSON(ctx, http.MethodDelete, path, companyID, userID, nil, nil)
}
