package bidgen

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm/clause"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/repo/agentclient"
)

// scoringFieldKey 招标解析产出的评分标准固定字段
const scoringFieldKey = "scoring_criteria_table"

type evidenceFact struct {
	Ref   string
	Name  string
	Value string
}

// scoringRow 评分标准表的一行（来自招标解析的“评分标准与评分办法”固定字段）
type scoringRow struct {
	Ref      string
	Index    string
	Item     string
	Score    string
	Standard string
	Response string
}

// materialImage 素材图片（含图片自身的名称与描述）
type materialImage struct {
	ID        int64
	ObjectKey string
	Name      string
	Desc      string
}

// materialCard 渲染章节图片与业绩表所需的素材卡片（由 bid-agent pgvector 检索结果转换）
type materialCard struct {
	Ref    string
	ID     int64
	Type   string
	Name   string
	Desc   string
	Fields map[string]string
	Labels []string
	OCR    string
	Images []materialImage
}

// placeholderCard 用户选择“预留待补占位”的素材卡片元数据
type placeholderCard struct {
	PlaceholderID string
	NeedID        string
	NeedKey       string
	Name          string
	MaterialType  string
	Reason        string
	Necessity     string
	NeedImage     bool
}

// chapterEvidence 供 renderChapter 渲染 [[图:Mx]] / [[待补:Px]] / [[表:评分]] / [[表:业绩]] 使用的轻结构
type chapterEvidence struct {
	Scoring       []scoringRow
	Materials     []materialCard
	Placeholders  []placeholderCard
	materialBy    map[string]materialCard
	placeholderBy map[string]placeholderCard
}

func (e *chapterEvidence) reindex() {
	e.materialBy = make(map[string]materialCard, len(e.Materials))
	for _, item := range e.Materials {
		e.materialBy[item.Ref] = item
	}
	e.placeholderBy = make(map[string]placeholderCard, len(e.Placeholders))
	for _, item := range e.Placeholders {
		if item.PlaceholderID != "" {
			e.placeholderBy[strings.ToUpper(item.PlaceholderID)] = item
		}
	}
}

func (e *chapterEvidence) material(ref string) (materialCard, bool) {
	if e == nil || e.materialBy == nil {
		return materialCard{}, false
	}
	card, ok := e.materialBy[ref]
	return card, ok
}

func (e *chapterEvidence) placeholder(ref string) (placeholderCard, bool) {
	if e == nil || e.placeholderBy == nil {
		return placeholderCard{}, false
	}
	card, ok := e.placeholderBy[strings.ToUpper(strings.TrimSpace(ref))]
	return card, ok
}

// bidFactWhitelist 进入正文写作的招标事实白名单（全篇全局事实 F1..Fn）
var bidFactWhitelist = map[string]bool{
	"project_name":         true,
	"project_number":       true,
	"tenderer_name":        true,
	"procurement_scope":    true,
	"total_ceiling_amount": true,
	"bid_deadline":         true,
	"bid_validity_period":  true,
	"performance_security": true,
	"bid_security":         true,
	"procurement_method":   true,
}

// loadGlobalFacts 读取项目全局基础事实（F1..Fn），透传给 bid-agent 父图。
func (s *svcImpl) loadGlobalFacts(ctx context.Context, proj *model.BidGenProject) []evidenceFact {
	snapshot := s.projectSnapshot(ctx, proj)
	if snapshot == nil {
		return nil
	}
	fieldByID := make(map[int64]*model.BidAnalysisV3Field, len(snapshot.Fields))
	for _, field := range snapshot.Fields {
		fieldByID[field.ID] = field
	}
	facts := make([]evidenceFact, 0, len(bidFactWhitelist))
	seenKey := make(map[string]bool, len(bidFactWhitelist))
	for _, value := range snapshot.FieldValues {
		if value.ValueStatus != "active" && value.ValueStatus != "suggestion" {
			continue
		}
		field := fieldByID[value.FieldID]
		if field == nil || !bidFactWhitelist[field.FieldKey] || seenKey[field.FieldKey] {
			continue
		}
		text := truncateRunes(strings.TrimSpace(value.DisplayValue), 300)
		if text == "" {
			continue
		}
		seenKey[field.FieldKey] = true
		facts = append(facts, evidenceFact{
			Ref:   fmt.Sprintf("F%d", len(facts)+1),
			Name:  strings.TrimSpace(field.DisplayName),
			Value: text,
		})
	}
	return facts
}

// projectSnapshot 读取项目来源快照；失败时返回 nil 并降级。
func (s *svcImpl) projectSnapshot(ctx context.Context, proj *model.BidGenProject) *bidSourceSnapshotPayload {
	if proj == nil {
		return nil
	}
	snapshot, err := s.loadSourceSnapshot(ctx, proj.ID)
	if err != nil {
		return nil
	}
	return snapshot
}

// loadScoringRows 读取招标解析产出的“评分标准与评分办法”结构化全量表格（S1..Sn）。
func (s *svcImpl) loadScoringRows(ctx context.Context, proj *model.BidGenProject) []scoringRow {
	if proj == nil || proj.TenderProjectID <= 0 {
		return nil
	}
	db := s.repo.DB()
	if db == nil {
		return nil
	}
	var runID int64
	if err := db.WithContext(ctx).Table("bid_analysis_v3_project").
		Select("current_run_id").Where("id = ?", proj.TenderProjectID).Scan(&runID).Error; err != nil {
		return nil
	}
	if runID <= 0 {
		return nil
	}
	var row struct {
		NormalizedValueJSON string
		DisplayValue        string
	}
	err := db.WithContext(ctx).Table("bid_analysis_v3_field f").
		Select("v.normalized_value_json, v.display_value").
		Joins("JOIN bid_analysis_v3_field_value v ON v.field_id = f.id").
		Where("f.project_id = ? AND f.field_key = ? AND (v.run_id = ? OR v.origin = 'user') AND v.value_status IN ('active','suggestion')",
			proj.TenderProjectID, scoringFieldKey, runID).
		Order("v.id DESC").Limit(1).Scan(&row).Error
	if err != nil {
		return nil
	}

	rows := parsePipeTable(row.DisplayValue)
	if len(rows) < 2 {
		rows = rowsFromNormalizedJSON(row.NormalizedValueJSON)
	}
	return mapScoringRows(rows)
}

func rowsFromNormalizedJSON(raw string) [][]string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !json.Valid([]byte(raw)) {
		return nil
	}
	var normalized map[string]any
	if err := json.Unmarshal([]byte(raw), &normalized); err != nil {
		return nil
	}
	dataJSON, _ := normalized["data_json"].(string)
	if strings.TrimSpace(dataJSON) == "" || !json.Valid([]byte(dataJSON)) {
		return nil
	}
	var payload struct {
		Rows [][]string `json:"rows"`
	}
	if err := json.Unmarshal([]byte(dataJSON), &payload); err != nil {
		return nil
	}
	return payload.Rows
}

// mapScoringRows 把二维表映射为结构化评分行：先按表头列名匹配，匹配不到再按位置兜底。
func mapScoringRows(rows [][]string) []scoringRow {
	if len(rows) < 2 {
		return nil
	}
	header := rows[0]
	index := map[string]int{}
	for i, cell := range header {
		cleaned := strings.TrimSpace(cell)
		switch {
		case strings.Contains(cleaned, "序号"):
			index["index"] = i
		case strings.Contains(cleaned, "评分项") || strings.Contains(cleaned, "评审因素") || strings.Contains(cleaned, "评审内容"):
			if _, exists := index["item"]; !exists {
				index["item"] = i
			}
		case strings.Contains(cleaned, "分值") || strings.Contains(cleaned, "分数") || strings.Contains(cleaned, "权重"):
			index["score"] = i
		case strings.Contains(cleaned, "标准") || strings.Contains(cleaned, "细则"):
			index["standard"] = i
		case strings.Contains(cleaned, "响应"):
			index["response"] = i
		}
	}
	if _, ok := index["item"]; !ok {
		index["index"], index["item"], index["score"], index["standard"] = 0, 1, 2, 3
	}

	at := func(row []string, key string) string {
		position, ok := index[key]
		if !ok || position < 0 || position >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[position])
	}

	result := make([]scoringRow, 0, len(rows)-1)
	for _, row := range rows[1:] {
		item := at(row, "item")
		if item == "" {
			continue
		}
		result = append(result, scoringRow{
			Ref:      fmt.Sprintf("S%d", len(result)+1),
			Index:    at(row, "index"),
			Item:     truncateRunes(item, 120),
			Score:    at(row, "score"),
			Standard: truncateRunes(at(row, "standard"), 300),
			Response: truncateRunes(at(row, "response"), 200),
		})
	}
	return result
}

// detectProjectAnonymousHint 自动探测招标解析条款/事实中是否包含“暗标”要求。
func (s *svcImpl) detectProjectAnonymousHint(ctx context.Context, proj *model.BidGenProject) bool {
	if proj == nil {
		return false
	}
	snapshot := s.projectSnapshot(ctx, proj)
	if snapshot != nil {
		for _, cl := range snapshot.Clauses {
			if cl == nil {
				continue
			}
			if containsAnonymousSignal(cl.Title) || containsAnonymousSignal(cl.Content) {
				return true
			}
		}
		for _, fv := range snapshot.FieldValues {
			if fv == nil {
				continue
			}
			if containsAnonymousSignal(fv.DisplayValue) {
				return true
			}
		}
	}
	if proj.TenderProjectID > 0 {
		if clauses, err := s.analysisSvc.Clauses(ctx, proj.TenderProjectID); err == nil {
			for _, cl := range clauses {
				if cl != nil && (containsAnonymousSignal(cl.Title) || containsAnonymousSignal(cl.Content)) {
					return true
				}
			}
		}
	}
	return false
}

func containsAnonymousSignal(text string) bool {
	if text == "" {
		return false
	}
	if strings.Contains(text, "非暗标") || strings.Contains(text, "不采用暗标") || strings.Contains(text, "不适用暗标") {
		return false
	}
	return strings.Contains(text, "暗标") || strings.Contains(text, "技术暗标") || strings.Contains(text, "盲评")
}

// resolveAnonymousAndForbiddenTerms 解析最终暗标开关与企业违禁词列表。
func (s *svcImpl) resolveAnonymousAndForbiddenTerms(
	ctx context.Context,
	proj *model.BidGenProject,
	explicitAnonymous *bool,
	extraTerms []string,
) (bool, []string) {
	isAnonymous := false
	if explicitAnonymous != nil {
		isAnonymous = *explicitAnonymous
	} else {
		isAnonymous = s.detectProjectAnonymousHint(ctx, proj)
	}
	if !isAnonymous {
		return false, nil
	}

	seen := make(map[string]bool)
	var terms []string
	addTerm := func(raw string) {
		t := strings.TrimSpace(raw)
		if len([]rune(t)) < 2 {
			return
		}
		lower := strings.ToLower(t)
		if seen[lower] {
			return
		}
		seen[lower] = true
		terms = append(terms, t)
	}

	if proj != nil && proj.UserCompanyID > 0 {
		ac := newGinCtx(ctx, proj.UserID)
		if companyName, err := s.mat.GetCompanyName(ac, proj.UserCompanyID); err == nil {
			name := strings.TrimSpace(companyName)
			if name != "" {
				addTerm(name)
				for _, derived := range deriveCompanyShortNames(name) {
					addTerm(derived)
				}
			}
		}
	}
	for _, extra := range extraTerms {
		addTerm(extra)
	}
	return true, terms
}

// deriveCompanyShortNames 从企业全称推导常见简称/字号，提升暗标违禁词拦截覆盖率。
func deriveCompanyShortNames(fullName string) []string {
	cleaned := strings.TrimSpace(fullName)
	if len([]rune(cleaned)) < 4 {
		return nil
	}
	suffixes := []string{
		"股份有限公司",
		"有限责任公司",
		"集团有限公司",
		"科技有限公司",
		"信息技术有限公司",
		"信息科技有限公司",
		"工程有限公司",
		"有限公司",
		"集团",
	}
	var out []string
	for _, suf := range suffixes {
		if strings.HasSuffix(cleaned, suf) {
			trimmed := strings.TrimSpace(strings.TrimSuffix(cleaned, suf))
			if len([]rune(trimmed)) >= 2 {
				out = append(out, trimmed)
			}
		}
	}
	return out
}

// buildChapterEvidenceFromAgent 将 bid-agent 返回的素材、待补占位与评分行映射为 renderChapter 所需的 chapterEvidence。
func buildChapterEvidenceFromAgent(
	allScoring []scoringRow,
	scoringRefs []string,
	agentMaterials []agentclient.BidGenMaterialCard,
	agentPlaceholders ...agentclient.BidGenPlaceholderCard,
) *chapterEvidence {
	ev := &chapterEvidence{}
	if len(scoringRefs) > 0 {
		refSet := make(map[string]bool, len(scoringRefs))
		for _, r := range scoringRefs {
			refSet[strings.ToUpper(strings.TrimSpace(r))] = true
		}
		for _, row := range allScoring {
			if refSet[strings.ToUpper(row.Ref)] {
				ev.Scoring = append(ev.Scoring, row)
			}
		}
	}
	for _, m := range agentMaterials {
		card := materialCard{
			Ref:    strings.ToUpper(strings.TrimSpace(m.Ref)),
			ID:     m.MaterialID,
			Type:   m.MaterialType,
			Name:   strings.TrimSpace(m.Name),
			Desc:   strings.TrimSpace(m.Description),
			Fields: flattenAgentMaterialFields(m.StructuredJSON),
			Labels: m.Labels,
			OCR:    m.OCRText,
		}
		for _, img := range m.ImageMeta {
			if strings.TrimSpace(img.ObjectKey) == "" {
				continue
			}
			card.Images = append(card.Images, materialImage{
				ID:        img.ImageID,
				ObjectKey: strings.TrimSpace(img.ObjectKey),
				Name:      strings.TrimSpace(img.Name),
				Desc:      strings.TrimSpace(img.Description),
			})
		}
		ev.Materials = append(ev.Materials, card)
	}
	for _, p := range agentPlaceholders {
		pid := strings.ToUpper(strings.TrimSpace(p.PlaceholderID))
		if pid == "" {
			continue
		}
		ev.Placeholders = append(ev.Placeholders, placeholderCard{
			PlaceholderID: pid,
			NeedID:        strings.TrimSpace(p.NeedID),
			NeedKey:       strings.TrimSpace(p.NeedKey),
			Name:          strings.TrimSpace(p.Name),
			MaterialType:  strings.TrimSpace(p.MaterialType),
			Reason:        strings.TrimSpace(p.Reason),
			Necessity:     strings.TrimSpace(p.Necessity),
			NeedImage:     p.NeedImage,
		})
	}
	ev.reindex()
	return ev
}

var materialFieldLabels = map[string]string{
	"cert_type":         "证书类型",
	"cert_number":       "证书编号",
	"holder_name":       "持证人/单位",
	"issuing_authority": "发证机关",
	"valid_from":        "有效期起",
	"valid_to":          "有效期止",
	"scope":             "资质范围",
	"project_name":      "项目名称",
	"client":            "业主单位",
	"contract_amount":   "合同金额",
	"completion_date":   "完工时间",
	"summary":           "项目概况",
}

func flattenAgentMaterialFields(fields map[string]any) map[string]string {
	if len(fields) == 0 {
		return nil
	}
	result := make(map[string]string, len(fields))
	for key, raw := range fields {
		if raw == nil {
			continue
		}
		label := key
		if mapped, ok := materialFieldLabels[key]; ok {
			label = mapped
		}
		switch typed := raw.(type) {
		case string:
			if value := strings.TrimSpace(typed); value != "" {
				result[label] = truncateRunes(value, 200)
			}
		case float64:
			result[label] = strings.TrimSpace(fmt.Sprintf("%v", typed))
		case bool:
			result[label] = fmt.Sprintf("%v", typed)
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// saveAgentChapterSpec 将 bid-agent 产出的新写作规格与语义级覆盖明细持久化到 bid_gen_chapter_spec。
func (s *svcImpl) saveAgentChapterSpec(
	ctx context.Context,
	proj *model.BidGenProject,
	outlineID, taskID int64,
	targetWords int,
	specMap map[string]any,
	scoringRows []scoringRow,
	figures []chapterFigure,
	coverage []map[string]any,
	modelName string,
) error {
	db := s.repo.DB()
	if db == nil || proj == nil {
		return nil
	}
	pointsJSON := marshalJSONFallback(specMap["points"], "[]")
	tablesJSON := marshalJSONFallback(specMap["tables"], "[]")
	scoringJSON := marshalJSONFallback(scoringRows, "[]")
	figuresJSON := marshalJSONFallback(figures, "[]")
	evidenceJSON := marshalJSONFallback(map[string]any{
		"scoring_refs":  specMap["scoring_refs"],
		"material_refs": specMap["material_refs"],
		"material_ids":  specMap["material_ids"],
	}, "{}")
	coverageJSON := marshalJSONFallback(coverage, "[]")

	record := &model.BidGenChapterSpec{
		ProjectID:    proj.ID,
		OutlineID:    outlineID,
		GenTaskID:    taskID,
		TargetWords:  int32(targetWords),
		PointsJSON:   pointsJSON,
		EvidenceJSON: evidenceJSON,
		TablesJSON:   tablesJSON,
		FiguresJSON:  figuresJSON,
		ScoringJSON:  scoringJSON,
		CoverageJSON: coverageJSON,
		Model:        modelName,
	}
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "project_id"}, {Name: "outline_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"gen_task_id", "target_words", "points_json", "evidence_json",
			"tables_json", "figures_json", "scoring_json", "coverage_json", "model", "updated_at",
		}),
	}).Create(record).Error
}

func marshalJSONFallback(value any, fallback string) string {
	if value == nil {
		return fallback
	}
	b, err := json.Marshal(value)
	if err != nil || len(b) == 0 || string(b) == "null" {
		return fallback
	}
	return string(b)
}

func levelPrefix(level int32) string {
	switch level {
	case 1:
		return "一级"
	case 2:
		return "二级"
	case 3:
		return "三级"
	default:
		return "四级"
	}
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}
