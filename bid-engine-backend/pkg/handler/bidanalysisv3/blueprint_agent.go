package bidanalysisv3

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/entity"
	"bid-engine/pkg/repo/agentclient"
	repollm "bid-engine/pkg/repo/llm"
	"bid-engine/pkg/repo/sysllm"
)

const (
	blueprintAgentTimeout       = 7 * time.Minute
	blueprintEngineLangGraphV2  = "langgraph_v2"
	blueprintMaxSubmissionRunes = 30000
	blueprintScoringFieldKey    = "scoring_criteria_table"
)

var reScoreNumber = regexp.MustCompile(`(\d+(?:\.\d+)?)`)

// blueprintTraceItem 持久化到 bid_analysis_v3_blueprint_generation.trace_json 的执行轨迹。
type blueprintTraceItem struct {
	StepKey   string         `json:"step_key"`
	Node      string         `json:"node"`
	ToolName  string         `json:"tool_name,omitempty"`
	Title     string         `json:"title"`
	Status    string         `json:"status"`
	Progress  int            `json:"progress,omitempty"`
	Detail    map[string]any `json:"detail,omitempty"`
	UpdatedAt int64          `json:"updated_at"`
}

// blueprintNodeWithSpec 前端蓝图详情接口返回的节点 DTO（完全兼容旧字段，仅增量附加 spec）。
type blueprintNodeWithSpec struct {
	*model.BidAnalysisV3Blueprint
	Spec *blueprintNodeSpecDTO `json:"spec,omitempty"`
}

type blueprintNodeSpecDTO struct {
	ChapterType        string                                  `json:"chapter_type"`
	ScoringRefs        []agentclient.BlueprintScoringRef       `json:"scoring_refs"`
	ScoreWeight        float64                                 `json:"score_weight"`
	RequiredMaterials  []agentclient.BlueprintRequiredMaterial `json:"required_materials"`
	FormatTemplateText string                                  `json:"format_template_text"`
	WritingGuidance    string                                  `json:"writing_guidance"`
	SuggestedWords     int32                                   `json:"suggested_words"`
	TenderBlockRefs    []agentclient.BlueprintTenderBlockRef   `json:"tender_block_refs"`
}

type associatedBidSummaryDTO struct {
	BidProjectID int64     `json:"bid_project_id"`
	GenerationID int64     `json:"generation_id"`
	Version      int32     `json:"version"`
	CreatedAt    time.Time `json:"created_at"`
}

func upsertBlueprintTrace(traces []blueprintTraceItem, evt agentclient.AgentTraceEventPayload) []blueprintTraceItem {
	now := time.Now().UnixMilli()
	status := strings.TrimSpace(evt.Status)
	if status == "" {
		status = "done"
	}
	stepKey := strings.TrimSpace(evt.StepKey)
	if stepKey != "" {
		for i := range traces {
			if traces[i].StepKey == stepKey {
				traces[i].Status = status
				if strings.TrimSpace(evt.Title) != "" {
					traces[i].Title = strings.TrimSpace(evt.Title)
				}
				if strings.TrimSpace(evt.ToolName) != "" {
					traces[i].ToolName = strings.TrimSpace(evt.ToolName)
				}
				if len(evt.Detail) > 0 {
					traces[i].Detail = evt.Detail
				}
				if evt.Progress > 0 {
					traces[i].Progress = evt.Progress
				}
				traces[i].UpdatedAt = now
				return traces
			}
		}
	}
	return append(traces, blueprintTraceItem{
		StepKey:   stepKey,
		Node:      strings.TrimSpace(evt.Node),
		ToolName:  strings.TrimSpace(evt.ToolName),
		Title:     strings.TrimSpace(evt.Title),
		Status:    status,
		Progress:  evt.Progress,
		Detail:    evt.Detail,
		UpdatedAt: now,
	})
}

func computeBlueprintProgress(status string, traces []blueprintTraceItem) int {
	if status == "succeeded" {
		return 100
	}
	maxPct := 0
	for _, tr := range traces {
		if tr.Progress > maxPct {
			maxPct = tr.Progress
		}
	}
	if maxPct > 0 {
		if status == "running" && maxPct >= 100 {
			return 98
		}
		return maxPct
	}
	if status == "running" {
		return 5
	}
	return 0
}

func extractLangfuseURLFromTraces(traces []blueprintTraceItem) string {
	for i := len(traces) - 1; i >= 0; i-- {
		if raw, ok := traces[i].Detail["langfuse_trace_url"]; ok {
			if s, okStr := raw.(string); okStr && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func (s *Service) resolveBlueprintAgentConfigs(ctx context.Context, userID int64) (agentclient.LLMConfig, *agentclient.EmbeddingConfig, error) {
	llmCtx := repollm.WithUserID(ctx, userID)
	cfg := repollm.ResolveConfig(llmCtx, llmFeatureBlueprint)
	if cfg == nil {
		return agentclient.LLMConfig{}, nil, repollm.ErrLLMNotConfigured
	}
	maxOut := cfg.DefaultMaxTokens
	if maxOut <= 0 || maxOut < 8192 {
		maxOut = 12288
	}
	if maxOut > 16384 {
		maxOut = 16384
	}
	llmCfg := agentclient.LLMConfig{
		BaseURL:             cfg.BaseURL,
		APIKey:              cfg.APIKey,
		Model:               cfg.Model,
		EndpointPath:        cfg.EndpointPath,
		ContextWindowTokens: cfg.ContextWindowTokens,
		MaxOutputTokens:     maxOut,
		Temperature:         0.2,
	}
	var embCfg *agentclient.EmbeddingConfig
	if emb, _, embErr := sysllm.GetInstance().ResolveEmbedding(ctx); embErr == nil && emb != nil && strings.TrimSpace(emb.APIKey) != "" {
		embCfg = &agentclient.EmbeddingConfig{
			BaseURL:      emb.BaseURL,
			APIKey:       emb.APIKey,
			Model:        emb.Model,
			EndpointPath: emb.EndpointPath,
			Dimensions:   emb.Dimensions,
		}
	}
	return llmCfg, embCfg, nil
}

func (s *Service) runBlueprintGenerationV2(ctx context.Context, payload BlueprintPayload) error {
	startedAt := time.Now()
	db := s.repo.DB().WithContext(ctx)
	res := db.Model(&model.BidAnalysisV3BlueprintGeneration{}).
		Where("id=? AND project_id=? AND run_id=? AND status IN ('pending','failed')", payload.GenerationID, payload.ProjectID, payload.RunID).
		Updates(map[string]any{
			"status":         "running",
			"engine_version": blueprintEngineLangGraphV2,
			"attempts":       gorm.Expr("attempts + 1"),
			"started_at":     startedAt,
			"completed_at":   nil,
			"last_error":     "",
			"trace_json":     "[]",
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return nil
	}

	p, err := s.repo.Project(ctx, payload.ProjectID, 0)
	if err != nil {
		return err
	}
	if p.CurrentRunID != payload.RunID || (p.Status != "succeeded" && p.Status != "succeeded_with_warnings") {
		return fmt.Errorf("来源解析运行已失效")
	}

	documentTitle, err := s.resolveBlueprintDocumentTitle(ctx, payload.ProjectID, payload.RunID, payload.UserID)
	if err != nil {
		return fmt.Errorf("确定标书名称失败: %w", err)
	}

	llmCfg, embCfg, err := s.resolveBlueprintAgentConfigs(ctx, payload.UserID)
	if err != nil {
		return err
	}

	// 确保 idx_tender_blocks 已同步，供 LangGraph 蓝图引擎全文检索招标格式与必交条件
	s.ensureInsightIndex(ctx, p, payload.RunID)

	req, contentHash, err := s.buildBlueprintGenerateRequest(ctx, p, payload.RunID, payload.GenerationID, documentTitle, llmCfg, embCfg)
	if err != nil {
		return err
	}

	callCtx, cancel := context.WithTimeout(ctx, blueprintAgentTimeout)
	defer cancel()

	traces := make([]blueprintTraceItem, 0, 12)
	var finalResp *agentclient.BlueprintResultResponse
	streamErr := agentclient.GetInstance().RunBlueprintGenerateStream(
		callCtx,
		int64(p.UserCompanyID),
		payload.UserID,
		req,
		func(evt agentclient.SSEEvent) error {
			switch evt.Event {
			case "agent_trace":
				var traceEvt agentclient.AgentTraceEventPayload
				if uErr := json.Unmarshal(evt.Data, &traceEvt); uErr == nil && strings.TrimSpace(traceEvt.Title) != "" {
					traces = upsertBlueprintTrace(traces, traceEvt)
					if raw, mErr := json.Marshal(traces); mErr == nil {
						_ = s.repo.DB().WithContext(context.WithoutCancel(ctx)).
							Model(&model.BidAnalysisV3BlueprintGeneration{}).
							Where("id=?", payload.GenerationID).
							Update("trace_json", string(raw)).Error
					}
				}
			case "result":
				var parsed agentclient.BlueprintResultResponse
				if uErr := json.Unmarshal(evt.Data, &parsed); uErr != nil {
					return uErr
				}
				finalResp = &parsed
			case "error":
				var errPayload struct {
					Message string `json:"message"`
				}
				_ = json.Unmarshal(evt.Data, &errPayload)
				if strings.TrimSpace(errPayload.Message) != "" {
					return errors.New(errPayload.Message)
				}
				return errors.New("标书蓝图规划流返回错误")
			}
			return nil
		},
	)
	if streamErr != nil {
		return streamErr
	}
	if finalResp == nil || len(finalResp.Nodes) == 0 {
		return fmt.Errorf("标书蓝图规划未返回有效目录节点")
	}

	return s.persistBlueprintAgentResult(ctx, payload.ProjectID, payload.RunID, payload.GenerationID, contentHash, finalResp, traces)
}

func (s *Service) buildBlueprintGenerateRequest(
	ctx context.Context,
	p *model.BidAnalysisV3Project,
	runID, generationID int64,
	documentTitle string,
	llmCfg agentclient.LLMConfig,
	embCfg *agentclient.EmbeddingConfig,
) (agentclient.BlueprintGenerateRequest, string, error) {
	db := s.repo.DB().WithContext(ctx)

	// 1. 摘要
	var summaryOverview string
	var summaryKeyPoints []string
	var summaryRow model.BidAnalysisV3Summary
	if err := db.Where("run_id=?", runID).First(&summaryRow).Error; err == nil && strings.TrimSpace(summaryRow.SummaryJSON) != "" {
		var parsed struct {
			Overview  string   `json:"overview"`
			KeyPoints []string `json:"key_points"`
		}
		if json.Unmarshal([]byte(summaryRow.SummaryJSON), &parsed) == nil {
			summaryOverview = strings.TrimSpace(parsed.Overview)
			summaryKeyPoints = parsed.KeyPoints
		}
	}

	// 2. 字段与证据
	type fieldValRow struct {
		FieldKey     string
		DisplayName  string
		DisplayValue string
		FieldValueID int64
	}
	var fieldRows []fieldValRow
	if err := db.Table("bid_analysis_v3_field f").
		Select("f.field_key, f.display_name, v.display_value, v.id AS field_value_id").
		Joins("JOIN bid_analysis_v3_field_value v ON v.field_id=f.id").
		Where("f.project_id=? AND (v.run_id=? OR v.origin='user') AND v.value_status IN ('active','suggestion')", p.ID, runID).
		Scan(&fieldRows).Error; err != nil {
		return agentclient.BlueprintGenerateRequest{}, "", err
	}
	fvIDs := make([]int64, 0, len(fieldRows))
	for _, r := range fieldRows {
		fvIDs = append(fvIDs, r.FieldValueID)
	}
	fvEvMap := map[int64][]int64{}
	if len(fvIDs) > 0 {
		var fvEvs []*model.BidAnalysisV3FieldValueEvidence
		if err := db.Where("field_value_id IN ?", fvIDs).Order("field_value_id,sort_order").Find(&fvEvs).Error; err == nil {
			for _, ev := range fvEvs {
				fvEvMap[ev.FieldValueID] = append(fvEvMap[ev.FieldValueID], ev.ID)
			}
		}
	}
	fields := make([]agentclient.BlueprintFieldInput, 0, len(fieldRows))
	for _, r := range fieldRows {
		if r.FieldKey == blueprintScoringFieldKey {
			continue // 评分标准表走独立结构化 scoring_rows 通道，避免重复占用 token
		}
		fields = append(fields, agentclient.BlueprintFieldInput{
			FieldKey:    r.FieldKey,
			DisplayName: r.DisplayName,
			Value:       truncateRunes(strings.TrimSpace(r.DisplayValue), 300),
			EvidenceIDs: fvEvMap[r.FieldValueID],
		})
	}

	// 3. 结构化评分标准表（S1..Sn）
	scoringRows := s.loadBlueprintScoringRows(ctx, p.ID, runID)

	// 4. 全量章节
	var chapterRows []*model.BidAnalysisV3Chapter
	if err := db.Where("project_id=? AND run_id=?", p.ID, runID).Order("sort_order,id").Find(&chapterRows).Error; err != nil {
		return agentclient.BlueprintGenerateRequest{}, "", err
	}
	chapters := make([]agentclient.BlueprintChapterInput, 0, len(chapterRows))
	chapterByID := make(map[int64]*model.BidAnalysisV3Chapter, len(chapterRows))
	formatChapterIDs := make([]int64, 0)
	for _, ch := range chapterRows {
		chapterByID[ch.ID] = ch
		chapters = append(chapters, agentclient.BlueprintChapterInput{
			ID:          ch.ID,
			ChapterType: ch.ChapterType,
			Title:       ch.ChapterTitle,
			PageStart:   ch.PageStart,
			PageEnd:     ch.PageEnd,
			Summary:     truncateRunes(strings.TrimSpace(ch.Summary), 220),
		})
		if isSubmissionOrFormatChapter(ch) {
			formatChapterIDs = append(formatChapterIDs, ch.ID)
		}
	}

	// 5. 全量条款 + 证据
	var clauseRows []*model.BidAnalysisV3Clause
	if err := db.Where("project_id=? AND run_id=?", p.ID, runID).Order("chapter_id,sort_order,id").Find(&clauseRows).Error; err != nil {
		return agentclient.BlueprintGenerateRequest{}, "", err
	}
	var clauseEvs []*model.BidAnalysisV3ClauseEvidence
	_ = db.Where("project_id=? AND run_id=?", p.ID, runID).Order("clause_id,sort_order").Find(&clauseEvs).Error
	clauseEvMap := map[int64][]int64{}
	for _, ev := range clauseEvs {
		clauseEvMap[ev.ClauseID] = append(clauseEvMap[ev.ClauseID], ev.ID)
	}
	clauses := make([]agentclient.BlueprintClauseInput, 0, len(clauseRows))
	for _, cl := range clauseRows {
		chTitle := ""
		if ch := chapterByID[cl.ChapterID]; ch != nil {
			chTitle = ch.ChapterTitle
		}
		clauses = append(clauses, agentclient.BlueprintClauseInput{
			ID:           cl.ID,
			ChapterID:    cl.ChapterID,
			ChapterTitle: chTitle,
			Title:        cl.Title,
			Content:      truncateRunes(strings.TrimSpace(cl.Content), 360),
			Importance:   cl.Importance,
			EvidenceIDs:  clauseEvMap[cl.ID],
		})
	}

	// 6. 投标文件组成/格式章节完整原文块（大幅放宽至 44000 字，不再按 12KB 硬截断）
	submissionBlocks := s.loadBlueprintSubmissionBlocks(ctx, p.ID, runID, formatChapterIDs, chapterByID)

	threadID := fmt.Sprintf("blueprint:%d:%d:%d", p.ID, runID, generationID)
	req := agentclient.BlueprintGenerateRequest{
		ProjectID:        p.ID,
		RunID:            runID,
		GenerationID:     generationID,
		ThreadID:         threadID,
		ProjectName:      p.Name,
		DocumentTitle:    documentTitle,
		SummaryOverview:  summaryOverview,
		SummaryKeyPoints: summaryKeyPoints,
		Fields:           fields,
		ScoringRows:      scoringRows,
		Chapters:         chapters,
		Clauses:          clauses,
		SubmissionBlocks: submissionBlocks,
		LLMConfig:        llmCfg,
		EmbeddingConfig:  embCfg,
	}
	rawForHash, _ := json.Marshal(struct {
		Title   string
		Scoring int
		Clauses int
		Blocks  int
	}{documentTitle, len(scoringRows), len(clauses), len(submissionBlocks)})
	return req, hashText(string(rawForHash)), nil
}

func isSubmissionOrFormatChapter(ch *model.BidAnalysisV3Chapter) bool {
	if ch == nil {
		return false
	}
	if ch.ChapterType == "submission" || ch.ChapterType == "qualification" {
		return true
	}
	title := strings.TrimSpace(ch.ChapterTitle)
	for _, kw := range []string{"投标文件", "响应文件", "格式", "附件", "文件组成", "编制要求", "资格审查", "须知前附表", "投标人须知"} {
		if strings.Contains(title, kw) {
			return true
		}
	}
	return false
}

func (s *Service) loadBlueprintSubmissionBlocks(
	ctx context.Context,
	projectID, runID int64,
	chapterIDs []int64,
	chapterByID map[int64]*model.BidAnalysisV3Chapter,
) []agentclient.BlueprintTextBlockInput {
	db := s.repo.DB().WithContext(ctx)
	type blockJoinRow struct {
		BlockID   int64
		ChapterID int64
		PageNo    int32
		BlockType string
		Text      string
	}
	var rows []blockJoinRow
	if len(chapterIDs) > 0 {
		_ = db.Table("bid_analysis_v3_chapter_block cb").
			Select("b.id AS block_id, cb.chapter_id, b.page_no, b.block_type, b.text").
			Joins("JOIN bid_analysis_v3_document_block b ON b.id=cb.block_id").
			Where("cb.chapter_id IN ? AND b.run_id=?", chapterIDs, runID).
			Order("b.page_no ASC, b.block_index ASC, b.id ASC").
			Limit(500).
			Scan(&rows).Error
	}
	if len(rows) == 0 {
		// 若未能通过章节映射命中，按全文关键词兜底捞取
		var fallbackBlocks []*model.BidAnalysisV3DocumentBlock
		_ = db.Where(
			"project_id=? AND run_id=? AND (text LIKE ? OR text LIKE ? OR text LIKE ? OR text LIKE ? OR text LIKE ?)",
			projectID, runID, "%投标文件格式%", "%投标文件组成%", "%开标一览表%", "%授权委托书%", "%资格审查%",
		).Order("page_no ASC, block_index ASC").Limit(160).Find(&fallbackBlocks).Error
		for _, b := range fallbackBlocks {
			rows = append(rows, blockJoinRow{
				BlockID:   b.ID,
				PageNo:    b.PageNo,
				BlockType: b.BlockType,
				Text:      b.Text,
			})
		}
	}

	out := make([]agentclient.BlueprintTextBlockInput, 0, len(rows))
	usedRunes := 0
	seen := make(map[int64]bool, len(rows))
	for _, r := range rows {
		if seen[r.BlockID] {
			continue
		}
		text := strings.TrimSpace(r.Text)
		if text == "" {
			continue
		}
		seen[r.BlockID] = true
		rLen := len([]rune(text))
		if usedRunes+rLen > blueprintMaxSubmissionRunes {
			remain := blueprintMaxSubmissionRunes - usedRunes
			if remain > 150 {
				text = truncateRunes(text, remain)
			} else {
				break
			}
		}
		usedRunes += len([]rune(text))
		chTitle, chType := "", ""
		if ch := chapterByID[r.ChapterID]; ch != nil {
			chTitle = ch.ChapterTitle
			chType = ch.ChapterType
		}
		out = append(out, agentclient.BlueprintTextBlockInput{
			BlockID:      r.BlockID,
			ChapterID:    r.ChapterID,
			ChapterTitle: chTitle,
			ChapterType:  chType,
			PageNo:       r.PageNo,
			BlockType:    r.BlockType,
			Content:      text,
		})
	}
	return out
}

// loadBlueprintScoringRows 从招标解析的“评分标准与评分办法”固定字段提取结构化 S1..Sn 列表。
func (s *Service) loadBlueprintScoringRows(ctx context.Context, projectID, runID int64) []agentclient.BlueprintScoringRowInput {
	db := s.repo.DB().WithContext(ctx)
	var field model.BidAnalysisV3Field
	if err := db.Where("project_id=? AND field_key=?", projectID, blueprintScoringFieldKey).First(&field).Error; err != nil {
		return nil
	}
	var fv model.BidAnalysisV3FieldValue
	if err := db.Where("field_id=? AND (run_id=? OR origin='user') AND value_status='active'", field.ID, runID).
		Order("id DESC").First(&fv).Error; err != nil {
		return nil
	}

	var matrix [][]string
	var dt model.BidAnalysisV3DerivedTable
	if err := db.Where("field_value_id=?", fv.ID).Order("id ASC").First(&dt).Error; err == nil && strings.TrimSpace(dt.DataJSON) != "" {
		matrix = decodeBlueprintTableMatrix(dt.DataJSON)
	}
	if len(matrix) < 2 && strings.TrimSpace(fv.DisplayValue) != "" {
		matrix = parseBlueprintMarkdownTable(fv.DisplayValue)
	}
	if len(matrix) < 2 {
		return nil
	}
	return mapMatrixToBlueprintScoringRows(matrix)
}

func decodeBlueprintTableMatrix(raw string) [][]string {
	var direct [][]string
	if err := json.Unmarshal([]byte(raw), &direct); err == nil && len(direct) >= 2 {
		return direct
	}
	var obj struct {
		Headers []string   `json:"headers"`
		Rows    [][]string `json:"rows"`
	}
	if err := json.Unmarshal([]byte(raw), &obj); err == nil && len(obj.Rows) > 0 {
		out := make([][]string, 0, len(obj.Rows)+1)
		if len(obj.Headers) > 0 {
			out = append(out, obj.Headers)
		}
		out = append(out, obj.Rows...)
		return out
	}
	return nil
}

func parseBlueprintMarkdownTable(md string) [][]string {
	lines := strings.Split(md, "\n")
	var rows [][]string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "|") {
			continue
		}
		trimmed := strings.Trim(line, "|")
		parts := strings.Split(trimmed, "|")
		if len(parts) < 2 {
			continue
		}
		isSep := true
		cells := make([]string, 0, len(parts))
		for _, p := range parts {
			c := strings.TrimSpace(p)
			if c != "" && strings.Trim(c, "-: ") != "" {
				isSep = false
			}
			cells = append(cells, c)
		}
		if isSep {
			continue
		}
		rows = append(rows, cells)
	}
	return rows
}

func mapMatrixToBlueprintScoringRows(matrix [][]string) []agentclient.BlueprintScoringRowInput {
	header := matrix[0]
	idxCol, itemCol, scoreCol, stdCol, respCol := -1, -1, -1, -1, -1
	for i, h := range header {
		c := strings.ReplaceAll(strings.TrimSpace(h), " ", "")
		switch {
		case idxCol < 0 && (strings.Contains(c, "序号") || c == "编号"):
			idxCol = i
		case itemCol < 0 && (strings.Contains(c, "评分项") || strings.Contains(c, "评审因素") || strings.Contains(c, "评审内容") || strings.Contains(c, "评分因素") || strings.Contains(c, "项目")):
			itemCol = i
		case scoreCol < 0 && (strings.Contains(c, "分值") || strings.Contains(c, "权重") || strings.Contains(c, "满分") || strings.Contains(c, "分数")):
			scoreCol = i
		case stdCol < 0 && (strings.Contains(c, "评分标准") || strings.Contains(c, "评审标准") || strings.Contains(c, "评分细则") || strings.Contains(c, "标准")):
			stdCol = i
		case respCol < 0 && (strings.Contains(c, "响应") || strings.Contains(c, "证明") || strings.Contains(c, "要求")):
			respCol = i
		}
	}
	if itemCol < 0 {
		if len(header) >= 3 {
			itemCol = 1
		} else {
			itemCol = 0
		}
	}
	if scoreCol < 0 && len(header) >= 3 {
		scoreCol = 2
	}
	if stdCol < 0 && len(header) >= 4 {
		stdCol = 3
	}

	cellAt := func(row []string, col int) string {
		if col < 0 || col >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[col])
	}

	out := make([]agentclient.BlueprintScoringRowInput, 0, len(matrix)-1)
	seq := 1
	for _, row := range matrix[1:] {
		item := cellAt(row, itemCol)
		score := cellAt(row, scoreCol)
		std := cellAt(row, stdCol)
		if item == "" && std == "" {
			continue
		}
		if item == "" {
			item = truncateRunes(std, 40)
		}
		// 跳过“总计/合计”行
		if strings.Contains(item, "合计") || strings.Contains(item, "总分") || strings.Contains(item, "总计") {
			continue
		}
		idxText := cellAt(row, idxCol)
		if idxText == "" {
			idxText = strconv.Itoa(seq)
		}
		out = append(out, agentclient.BlueprintScoringRowInput{
			ScoreID:      fmt.Sprintf("S%d", seq),
			Index:        idxText,
			Item:         item,
			Score:        score,
			ScoreNumeric: parseScoreNumeric(score),
			Standard:     std,
			Response:     cellAt(row, respCol),
		})
		seq++
	}
	return out
}

func parseScoreNumeric(raw string) float64 {
	m := reScoreNumber.FindStringSubmatch(strings.TrimSpace(raw))
	if len(m) < 2 {
		return 0
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil || v < 0 || v > 1000 {
		return 0
	}
	return v
}

func (s *Service) persistBlueprintAgentResult(
	ctx context.Context,
	projectID, runID, generationID int64,
	contentHash string,
	resp *agentclient.BlueprintResultResponse,
	traces []blueprintTraceItem,
) error {
	coverageJSON, _ := json.Marshal(resp.CoverageReport)
	traceJSON, _ := json.Marshal(traces)

	return s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var generation model.BidAnalysisV3BlueprintGeneration
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&generation, generationID).Error; err != nil {
			return err
		}
		if generation.Status == "invalidated" {
			return nil
		}
		if err := tx.Where("blueprint_generation_id=?", generation.ID).Delete(&model.BidBlueprintNodeSpec{}).Error; err != nil {
			return err
		}
		if err := tx.Where("blueprint_generation_id=?", generation.ID).Delete(&model.BidAnalysisV3Blueprint{}).Error; err != nil {
			return err
		}

		ids := make(map[string]int64, len(resp.Nodes))
		for idx, item := range resp.Nodes {
			clauseJSON, _ := json.Marshal(nonNilInt64Slice(item.ClauseIDs))
			evidenceJSON, _ := json.Marshal(nonNilInt64Slice(item.EvidenceIDs))
			materialJSON, _ := json.Marshal(nonNilInt64Slice(item.MaterialIDs))

			nodeSource := strings.TrimSpace(item.NodeSource)
			if nodeSource == "" {
				nodeSource = "ai_suggested"
			}
			isRoot := item.ParentKey == "" || nodeSource == "system_root"
			suggestionStatus := "accepted"
			if nodeSource == "ai_suggested" {
				suggestionStatus = "pending"
			}
			node := &model.BidAnalysisV3Blueprint{
				ProjectID:             projectID,
				RunID:                 runID,
				BlueprintGenerationID: generation.ID,
				ParentID:              ids[item.ParentKey],
				Level:                 item.Level,
				SortOrder:             int32(idx + 1),
				Title:                 strings.TrimSpace(item.Title),
				ClauseIdsJSON:         string(clauseJSON),
				MaterialIdsJSON:       string(materialJSON),
				EvidenceIdsJSON:       string(evidenceJSON),
				NodeSource:            nodeSource,
				SuggestionStatus:      suggestionStatus,
				IsRequiredFile:        item.IsRequiredFile && !isRoot,
				IsUserAdded:           nodeSource == "user_added",
				IsAiSuggested:         nodeSource == "ai_suggested",
				IsLocked:              isRoot || nodeSource == "tender_required",
			}
			if isRoot {
				node.ParentID = 0
				node.Level = 1
				node.NodeSource = "system_root"
				node.IsLocked = true
				node.IsAiSuggested = false
				node.IsRequiredFile = false
				node.SuggestionStatus = "accepted"
			}
			if err := tx.Create(node).Error; err != nil {
				return err
			}
			ids[item.NodeKey] = node.ID

			scoringRefsJSON, _ := json.Marshal(item.Spec.ScoringRefs)
			reqMaterialsJSON, _ := json.Marshal(item.Spec.RequiredMaterials)
			blockRefsJSON, _ := json.Marshal(item.Spec.TenderBlockRefs)
			chType := strings.TrimSpace(item.Spec.ChapterType)
			if chType == "" {
				chType = "overview"
			}
			specRow := &model.BidBlueprintNodeSpec{
				NodeID:                node.ID,
				BlueprintGenerationID: generation.ID,
				ProjectID:             projectID,
				ChapterType:           chType,
				ScoringRefsJSON:       string(scoringRefsJSON),
				ScoreWeight:           item.Spec.ScoreWeight,
				RequiredMaterialsJSON: string(reqMaterialsJSON),
				FormatTemplateText:    item.Spec.FormatTemplateText,
				WritingGuidance:       item.Spec.WritingGuidance,
				SuggestedWords:        item.Spec.SuggestedWords,
				TenderBlockRefsJSON:   string(blockRefsJSON),
			}
			if err := tx.Create(specRow).Error; err != nil {
				return err
			}
		}

		if err := renumberBlueprintTitlesInDB(tx, generation.ID); err != nil {
			return err
		}

		completedAt := time.Now()
		updates := map[string]any{
			"status":               "succeeded",
			"engine_version":       blueprintEngineLangGraphV2,
			"thread_id":            resp.ThreadID,
			"node_count":           len(resp.Nodes),
			"warning_count":        len(resp.Warnings),
			"coverage_report_json": string(coverageJSON),
			"trace_json":           string(traceJSON),
			"last_error":           "",
			"completed_at":         completedAt,
		}
		if strings.TrimSpace(resp.Model) != "" {
			updates["model"] = resp.Model
		}
		if contentHash != "" {
			updates["content_hash"] = contentHash
		}
		return tx.Model(&generation).Updates(updates).Error
	})
}

func nonNilInt64Slice(in []int64) []int64 {
	if in == nil {
		return []int64{}
	}
	return in
}

func (s *Service) loadBlueprintSpecsMap(ctx context.Context, generationID int64) map[int64]*blueprintNodeSpecDTO {
	out := map[int64]*blueprintNodeSpecDTO{}
	if generationID <= 0 {
		return out
	}
	var rows []*model.BidBlueprintNodeSpec
	if err := s.repo.DB().WithContext(ctx).Where("blueprint_generation_id=?", generationID).Find(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		dto := &blueprintNodeSpecDTO{
			ChapterType:        r.ChapterType,
			ScoreWeight:        r.ScoreWeight,
			FormatTemplateText: r.FormatTemplateText,
			WritingGuidance:    r.WritingGuidance,
			SuggestedWords:     r.SuggestedWords,
			ScoringRefs:        []agentclient.BlueprintScoringRef{},
			RequiredMaterials:  []agentclient.BlueprintRequiredMaterial{},
			TenderBlockRefs:    []agentclient.BlueprintTenderBlockRef{},
		}
		if strings.TrimSpace(r.ScoringRefsJSON) != "" {
			_ = json.Unmarshal([]byte(r.ScoringRefsJSON), &dto.ScoringRefs)
		}
		if strings.TrimSpace(r.RequiredMaterialsJSON) != "" {
			_ = json.Unmarshal([]byte(r.RequiredMaterialsJSON), &dto.RequiredMaterials)
		}
		if strings.TrimSpace(r.TenderBlockRefsJSON) != "" {
			_ = json.Unmarshal([]byte(r.TenderBlockRefsJSON), &dto.TenderBlockRefs)
		}
		out[r.NodeID] = dto
	}
	return out
}

func (s *Service) attachSpecsToNodes(ctx context.Context, generationID int64, nodes []*model.BidAnalysisV3Blueprint) []blueprintNodeWithSpec {
	specMap := s.loadBlueprintSpecsMap(ctx, generationID)
	out := make([]blueprintNodeWithSpec, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, blueprintNodeWithSpec{
			BidAnalysisV3Blueprint: n,
			Spec:                   specMap[n.ID],
		})
	}
	return out
}

func (s *Service) serializeCurrentBlueprintNodes(ctx context.Context, generationID int64) ([]agentclient.BlueprintNodeOutput, error) {
	var nodes []*model.BidAnalysisV3Blueprint
	if err := s.repo.DB().WithContext(ctx).
		Where("blueprint_generation_id=? AND suggestion_status<>'removed'", generationID).
		Order("sort_order,id").Find(&nodes).Error; err != nil {
		return nil, err
	}
	nodes = normalizeBlueprintNodesForOutline(nodes)
	specMap := s.loadBlueprintSpecsMap(ctx, generationID)
	keyByID := make(map[int64]string, len(nodes))
	for i, n := range nodes {
		if n.ParentID == 0 && n.NodeSource == "system_root" {
			keyByID[n.ID] = "root"
		} else {
			keyByID[n.ID] = fmt.Sprintf("node_%d", i+1)
		}
	}
	out := make([]agentclient.BlueprintNodeOutput, 0, len(nodes))
	for i, n := range nodes {
		var cIDs, eIDs, mIDs []int64
		_ = json.Unmarshal([]byte(defaultJSONArray(n.ClauseIdsJSON)), &cIDs)
		_ = json.Unmarshal([]byte(defaultJSONArray(n.EvidenceIdsJSON)), &eIDs)
		_ = json.Unmarshal([]byte(defaultJSONArray(n.MaterialIdsJSON)), &mIDs)
		specOut := agentclient.BlueprintNodeSpecOutput{ChapterType: "overview"}
		if sp := specMap[n.ID]; sp != nil {
			specOut = agentclient.BlueprintNodeSpecOutput{
				ChapterType:        sp.ChapterType,
				ScoringRefs:        sp.ScoringRefs,
				ScoreWeight:        sp.ScoreWeight,
				RequiredMaterials:  sp.RequiredMaterials,
				FormatTemplateText: sp.FormatTemplateText,
				WritingGuidance:    sp.WritingGuidance,
				SuggestedWords:     sp.SuggestedWords,
				TenderBlockRefs:    sp.TenderBlockRefs,
			}
		}
		out = append(out, agentclient.BlueprintNodeOutput{
			NodeKey:        keyByID[n.ID],
			ParentKey:      keyByID[n.ParentID],
			Title:          n.Title,
			Level:          n.Level,
			SortOrder:      int32(i + 1),
			NodeSource:     n.NodeSource,
			IsRequiredFile: n.IsRequiredFile,
			IsLocked:       n.IsLocked,
			ClauseIDs:      nonNilInt64Slice(cIDs),
			EvidenceIDs:    nonNilInt64Slice(eIDs),
			MaterialIDs:    nonNilInt64Slice(mIDs),
			Spec:           specOut,
		})
	}
	return out, nil
}

func (s *Service) latestBlueprintGeneration(ctx context.Context, projectID, runID int64) (*model.BidAnalysisV3BlueprintGeneration, error) {
	var generation model.BidAnalysisV3BlueprintGeneration
	err := s.repo.DB().WithContext(ctx).
		Where("project_id=? AND run_id=? AND status<>'invalidated'", projectID, runID).
		Order("id DESC").
		First(&generation).Error
	if err != nil {
		return nil, err
	}
	return &generation, nil
}

func (s *Service) associatedBidsForRun(ctx context.Context, projectID, runID int64) []associatedBidSummaryDTO {
	var gens []*model.BidAnalysisV3BlueprintGeneration
	_ = s.repo.DB().WithContext(ctx).
		Where("project_id=? AND run_id=? AND associated_bid_project_id>0", projectID, runID).
		Order("id DESC").
		Find(&gens).Error
	out := make([]associatedBidSummaryDTO, 0, len(gens))
	for _, g := range gens {
		out = append(out, associatedBidSummaryDTO{
			BidProjectID: g.AssociatedBidProjectID,
			GenerationID: g.ID,
			Version:      g.Version,
			CreatedAt:    g.UpdatedAt,
		})
	}
	return out
}

// RefineBlueprint POST /zb/v3/projects/:id/blueprint/refine
// 基于 LangGraph Checkpointer 对当前标书蓝图进行自然语言对话式微调。
func (s *Service) RefineBlueprint(c *gin.Context) {
	projectID, ok := parseID(c, "id")
	if !ok {
		return
	}
	var reqBody struct {
		Instruction string `json:"instruction"`
	}
	if err := c.ShouldBindJSON(&reqBody); err != nil || strings.TrimSpace(reqBody.Instruction) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "请输入蓝图调整指令"})
		return
	}
	if len([]rune(strings.TrimSpace(reqBody.Instruction))) > 2000 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "调整指令不能超过 2000 字"})
		return
	}
	userID := entity.GetUserIDFromCtx(c)
	p, err := s.repo.Project(c, projectID, userID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "项目不存在"})
		return
	}
	generation, err := s.editableBlueprint(c, projectID, userID)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": err.Error()})
		return
	}
	llmCfg, embCfg, err := s.resolveBlueprintAgentConfigs(c.Request.Context(), userID)
	if err != nil {
		code, msg := repollm.LLMErrorMeta(err)
		c.JSON(http.StatusBadRequest, gin.H{"code": code, "msg": msg})
		return
	}
	currentNodes, err := s.serializeCurrentBlueprintNodes(c.Request.Context(), generation.ID)
	if err != nil || len(currentNodes) == 0 {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "当前标书蓝图没有可调整的章节"})
		return
	}
	threadID := strings.TrimSpace(generation.ThreadID)
	if threadID == "" {
		threadID = fmt.Sprintf("blueprint:%d:%d:%d", p.ID, p.CurrentRunID, generation.ID)
	}
	docTitle := p.Name
	if len(currentNodes) > 0 && currentNodes[0].ParentKey == "" {
		docTitle = currentNodes[0].Title
	}
	scoringRows := s.loadBlueprintScoringRows(c.Request.Context(), p.ID, p.CurrentRunID)

	var clauseRows []*model.BidAnalysisV3Clause
	_ = s.repo.DB().WithContext(c).Where("project_id=? AND run_id=?", p.ID, p.CurrentRunID).Order("chapter_id,sort_order").Find(&clauseRows).Error
	var clauseEvs []*model.BidAnalysisV3ClauseEvidence
	_ = s.repo.DB().WithContext(c).Where("project_id=? AND run_id=?", p.ID, p.CurrentRunID).Order("clause_id,sort_order").Find(&clauseEvs).Error
	clauseEvMap := map[int64][]int64{}
	for _, ev := range clauseEvs {
		clauseEvMap[ev.ClauseID] = append(clauseEvMap[ev.ClauseID], ev.ID)
	}
	clauses := make([]agentclient.BlueprintClauseInput, 0, len(clauseRows))
	for _, cl := range clauseRows {
		clauses = append(clauses, agentclient.BlueprintClauseInput{
			ID:          cl.ID,
			Title:       cl.Title,
			Content:     truncateRunes(cl.Content, 240),
			Importance:  cl.Importance,
			EvidenceIDs: clauseEvMap[cl.ID],
		})
	}

	agentReq := agentclient.BlueprintRefineRequest{
		ProjectID:       p.ID,
		RunID:           p.CurrentRunID,
		GenerationID:    generation.ID,
		ThreadID:        threadID,
		Instruction:     strings.TrimSpace(reqBody.Instruction),
		CurrentNodes:    currentNodes,
		ProjectName:     p.Name,
		DocumentTitle:   docTitle,
		ScoringRows:     scoringRows,
		Clauses:         clauses,
		LLMConfig:       llmCfg,
		EmbeddingConfig: embCfg,
	}

	callCtx, cancel := context.WithTimeout(c.Request.Context(), blueprintAgentTimeout)
	defer cancel()

	var traces []blueprintTraceItem
	if strings.TrimSpace(generation.TraceJSON) != "" {
		_ = json.Unmarshal([]byte(generation.TraceJSON), &traces)
	}
	var finalResp *agentclient.BlueprintResultResponse
	streamErr := agentclient.GetInstance().RunBlueprintRefineStream(
		callCtx,
		int64(p.UserCompanyID),
		userID,
		agentReq,
		func(evt agentclient.SSEEvent) error {
			switch evt.Event {
			case "agent_trace":
				var traceEvt agentclient.AgentTraceEventPayload
				if uErr := json.Unmarshal(evt.Data, &traceEvt); uErr == nil && strings.TrimSpace(traceEvt.Title) != "" {
					traces = upsertBlueprintTrace(traces, traceEvt)
				}
			case "result":
				var parsed agentclient.BlueprintResultResponse
				if uErr := json.Unmarshal(evt.Data, &parsed); uErr != nil {
					return uErr
				}
				finalResp = &parsed
			case "error":
				var errPayload struct {
					Message string `json:"message"`
				}
				_ = json.Unmarshal(evt.Data, &errPayload)
				if strings.TrimSpace(errPayload.Message) != "" {
					return errors.New(errPayload.Message)
				}
				return errors.New("蓝图微调失败")
			}
			return nil
		},
	)
	if streamErr != nil {
		s.logger.Warnw("标书蓝图 AI 微调失败", "project_id", projectID, "err", streamErr)
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "蓝图微调失败：" + blueprintUserError(streamErr)})
		return
	}
	if finalResp == nil || len(finalResp.Nodes) == 0 {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "蓝图微调未返回有效目录，请重试"})
		return
	}
	if err := s.persistBlueprintAgentResult(c.Request.Context(), p.ID, p.CurrentRunID, generation.ID, "", finalResp, traces); err != nil {
		s.logger.Errorw("保存蓝图微调结果失败", "project_id", projectID, "err", err)
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "保存微调结果失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 200,
		"data": gin.H{
			"refine_summary":  finalResp.RefineSummary,
			"can_undo":        finalResp.CanUndo,
			"history_depth":   finalResp.HistoryDepth,
			"coverage_report": finalResp.CoverageReport,
		},
	})
}

// UndoBlueprintRefine POST /zb/v3/projects/:id/blueprint/undo
// 基于 LangGraph Checkpointer 回退到上一次对话式微调前的蓝图快照。
func (s *Service) UndoBlueprintRefine(c *gin.Context) {
	projectID, ok := parseID(c, "id")
	if !ok {
		return
	}
	userID := entity.GetUserIDFromCtx(c)
	p, err := s.repo.Project(c, projectID, userID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "项目不存在"})
		return
	}
	generation, err := s.editableBlueprint(c, projectID, userID)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": err.Error()})
		return
	}
	threadID := strings.TrimSpace(generation.ThreadID)
	if threadID == "" {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "没有可回退的历史快照"})
		return
	}

	resp, err := agentclient.GetInstance().UndoBlueprintRefine(
		c.Request.Context(),
		int64(p.UserCompanyID),
		userID,
		agentclient.BlueprintUndoRequest{
			ProjectID:    p.ID,
			GenerationID: generation.ID,
			ThreadID:     threadID,
		},
	)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "没有可回退的上一版本蓝图"})
		return
	}
	var traces []blueprintTraceItem
	if strings.TrimSpace(generation.TraceJSON) != "" {
		_ = json.Unmarshal([]byte(generation.TraceJSON), &traces)
	}
	traces = upsertBlueprintTrace(traces, agentclient.AgentTraceEventPayload{
		StepKey: fmt.Sprintf("blueprint:undo:%d", time.Now().Unix()),
		Node:    "refine_blueprint",
		Title:   "已回退至上一版本蓝图快照",
		Status:  "done",
	})
	if err := s.persistBlueprintAgentResult(c.Request.Context(), p.ID, p.CurrentRunID, generation.ID, "", resp, traces); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "保存回退结果失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code": 200,
		"data": gin.H{
			"refine_summary":  resp.RefineSummary,
			"can_undo":        resp.CanUndo,
			"history_depth":   resp.HistoryDepth,
			"coverage_report": resp.CoverageReport,
		},
	})
}

// RecheckBlueprintMaterials POST /zb/v3/projects/:id/blueprint/recheck-materials
// 重新扫描企业素材库向量索引，更新蓝图各章所需材料的就绪度（无需重新调用大模型）。
func (s *Service) RecheckBlueprintMaterials(c *gin.Context) {
	projectID, ok := parseID(c, "id")
	if !ok {
		return
	}
	userID := entity.GetUserIDFromCtx(c)
	p, err := s.repo.Project(c, projectID, userID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "项目不存在"})
		return
	}
	generation, err := s.latestBlueprintGeneration(c.Request.Context(), projectID, p.CurrentRunID)
	if err != nil || generation.Status != "succeeded" {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "当前没有已完成的标书蓝图"})
		return
	}
	emb, _, embErr := sysllm.GetInstance().ResolveEmbedding(c.Request.Context())
	if embErr != nil || emb == nil || strings.TrimSpace(emb.APIKey) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "系统尚未配置向量检索模型，无法复核素材库就绪度"})
		return
	}
	embCfg := agentclient.EmbeddingConfig{
		BaseURL: emb.BaseURL, APIKey: emb.APIKey, Model: emb.Model, EndpointPath: emb.EndpointPath, Dimensions: emb.Dimensions,
	}

	var nodes []*model.BidAnalysisV3Blueprint
	_ = s.repo.DB().WithContext(c).Where("blueprint_generation_id=?", generation.ID).Find(&nodes).Error
	nodeTitleByID := make(map[int64]string, len(nodes))
	for _, n := range nodes {
		nodeTitleByID[n.ID] = n.Title
	}
	var specs []*model.BidBlueprintNodeSpec
	if err := s.repo.DB().WithContext(c).Where("blueprint_generation_id=?", generation.ID).Find(&specs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "读取蓝图规格失败"})
		return
	}

	totalMat, readyMat, missingMat := 0, 0, 0
	missingList := make([]agentclient.BlueprintMissingMaterialSummary, 0)
	seenMissing := map[string]bool{}

	for _, sp := range specs {
		if strings.TrimSpace(sp.RequiredMaterialsJSON) == "" || sp.RequiredMaterialsJSON == "[]" {
			continue
		}
		var reqMats []agentclient.BlueprintRequiredMaterial
		if json.Unmarshal([]byte(sp.RequiredMaterialsJSON), &reqMats) != nil || len(reqMats) == 0 {
			continue
		}
		nodeMatIDs := make([]int64, 0)
		seenID := map[int64]bool{}
		for i := range reqMats {
			totalMat++
			q := strings.TrimSpace(reqMats[i].Query)
			if q == "" {
				q = strings.TrimSpace(reqMats[i].Name)
			}
			mtype := reqMats[i].MaterialType
			if mtype != "qualification" && mtype != "performance" && mtype != "template" {
				mtype = ""
			}
			hits, sErr := agentclient.GetInstance().SearchMaterials(c.Request.Context(), int64(p.UserCompanyID), userID, agentclient.MaterialSearchRequest{
				EmbeddingConfig: embCfg,
				Query:           q,
				MaterialType:    mtype,
				TopK:            3,
			})
			matchedIDs := make([]int64, 0)
			matchedNames := make([]string, 0)
			if sErr == nil {
				for _, h := range hits {
					if h.DenseScore >= 0.52 || h.LexicalScore >= 0.18 {
						matchedIDs = append(matchedIDs, h.MaterialID)
						matchedNames = append(matchedNames, h.Name)
						if !seenID[h.MaterialID] {
							seenID[h.MaterialID] = true
							nodeMatIDs = append(nodeMatIDs, h.MaterialID)
						}
					}
				}
			}
			if len(matchedIDs) > 0 {
				readyMat++
				reqMats[i].Readiness = "ready"
				reqMats[i].MatchedMaterialIDs = matchedIDs
				reqMats[i].MatchedNames = matchedNames
			} else {
				missingMat++
				reqMats[i].Readiness = "missing"
				reqMats[i].MatchedMaterialIDs = []int64{}
				reqMats[i].MatchedNames = []string{}
				if !seenMissing[reqMats[i].Name] {
					seenMissing[reqMats[i].Name] = true
					missingList = append(missingList, agentclient.BlueprintMissingMaterialSummary{
						Name:         reqMats[i].Name,
						MaterialType: reqMats[i].MaterialType,
						Mandatory:    reqMats[i].Mandatory,
						NodeTitle:    nodeTitleByID[sp.NodeID],
					})
				}
			}
		}
		rawReq, _ := json.Marshal(reqMats)
		_ = s.repo.DB().WithContext(c).Model(&model.BidBlueprintNodeSpec{}).Where("id=?", sp.ID).
			Update("required_materials_json", string(rawReq)).Error
		rawMatIDs, _ := json.Marshal(nodeMatIDs)
		_ = s.repo.DB().WithContext(c).Model(&model.BidAnalysisV3Blueprint{}).Where("id=?", sp.NodeID).
			Update("material_ids_json", string(rawMatIDs)).Error
	}

	var report agentclient.BlueprintCoverageReport
	if strings.TrimSpace(generation.CoverageReportJSON) != "" {
		_ = json.Unmarshal([]byte(generation.CoverageReportJSON), &report)
	}
	report.MaterialsTotal = totalMat
	report.MaterialsReady = readyMat
	report.MaterialsMissing = missingMat
	report.MissingMaterialsSummary = missingList
	rawReport, _ := json.Marshal(report)
	_ = s.repo.DB().WithContext(c).Model(&model.BidAnalysisV3BlueprintGeneration{}).
		Where("id=?", generation.ID).
		Update("coverage_report_json", string(rawReport)).Error

	c.JSON(http.StatusOK, gin.H{
		"code": 200,
		"data": gin.H{
			"coverage_report": report,
		},
	})
}
