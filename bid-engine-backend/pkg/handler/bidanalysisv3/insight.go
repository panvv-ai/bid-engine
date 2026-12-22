package bidanalysisv3

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/repo/agentclient"
	repov3 "bid-engine/pkg/repo/bidanalysisv3"
	repollm "bid-engine/pkg/repo/llm"
	"bid-engine/pkg/repo/sysllm"
)

// 洞察整编（content_consolidating 阶段）：
// Go 打包已通过证据校验的字段、条款与摘要草稿风险，推送给 bid-agent 的 TenderInsightGraph
// （规则一致性检查 → 风险整编绑定条款 → 疑点全文核实 → 去重排序截断 → critic 回环），
// 返回结果经 Go 二次校验（引用白名单、证据回查、数量上限、文案符号清洗）后写回摘要 risks。
// bid-agent 不可用时按规则兜底，只记一条诊断告警，绝不因此让整条流水线失败。
const (
	insightMustRisks       = 5
	insightWatchRisks      = 5
	insightConfirms        = 5
	insightMaxVerify       = 12
	insightAgentTimeout    = 240 * time.Second
	insightIndexTimeout    = 90 * time.Second
	insightClauseChars     = 600
	insightEvidencePerItem = 3
	insightQuoteChars      = 160
	insightMaxConcurrency  = 4
	insightFallbackReason  = "风险与待确认事项整编未完成，已使用摘要草稿兜底"
	insightEmptyOverview   = "文档摘要暂未生成，请结合字段、条款与原文完成核验。"
)

// 产品文案禁止直角引号：模型输出统一替换为中文双引号。
var cornerQuoteReplacer = strings.NewReplacer("「", "“", "」", "”", "『", "“", "』", "”")

var riskKeyNormalizer = regexp.MustCompile(`[\s\p{P}\p{S}]+`)

const insightProgressTotal int32 = 10

// runInsightCuration 执行洞察整编并写回摘要；返回的错误仅为基础设施/取消类错误。
func (s *Service) runInsightCuration(ctx context.Context, projectID, runID, userID int64) error {
	if err := s.repo.SetStage(ctx, projectID, runID, "content_consolidating", repov3.StageRunning, insightProgressTotal, 0, 0, ""); err != nil {
		return err
	}
	project, err := s.repo.Project(ctx, projectID, 0)
	if err != nil {
		return err
	}
	summary, payload, err := s.loadSummaryPayload(ctx, projectID, runID)
	if err != nil {
		return err
	}
	drafts := payload.Risks
	if payload.Insight != nil {
		// 已整编过（阶段重跑）：始终以原始草稿为输入，保证幂等。
		drafts = payload.DraftRisks
	}
	drafts = sanitizeDraftRisks(drafts)

	req, sources, err := s.buildInsightRequest(ctx, project, runID, payload.Overview, drafts)
	if err != nil {
		return err
	}

	items, meta, agentErr := s.callInsightAgent(ctx, project, runID, userID, req)
	if agentErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.logger.Warnw("洞察整编调用 bid-agent 失败，使用规则兜底", "project_id", projectID, "run_id", runID, "err", agentErr)
		items = fallbackInsightItems(drafts)
		meta = &summaryInsightMeta{Mode: "fallback", CandidateCount: len(drafts)}
	} else {
		items = s.validateInsightItems(ctx, runID, items, sources)
	}
	meta.GeneratedAtUnix = time.Now().Unix()

	payload.DraftRisks = drafts
	payload.Risks = items
	payload.Insight = meta
	if strings.TrimSpace(payload.Overview) == "" {
		payload.Overview = insightEmptyOverview
	}
	if err := s.saveSummaryPayload(ctx, projectID, runID, summary, payload); err != nil {
		return err
	}
	if agentErr != nil {
		if warnErr := s.repo.AddWarning(ctx, &model.BidAnalysisV3Warning{
			ProjectID: projectID, RunID: runID, Stage: "content_consolidating", Code: "insight_fallback",
			GroupKey: "code:insight_fallback", Severity: repov3.SeverityDiagnostic,
			Message: insightFallbackReason + "：" + repollm.FriendlyMessage(agentErr),
		}); warnErr != nil {
			return warnErr
		}
		return s.repo.SetStage(ctx, projectID, runID, "content_consolidating", repov3.StagePartial, insightProgressTotal, insightProgressTotal, 0, insightFallbackReason)
	}
	return s.repo.SetStage(ctx, projectID, runID, "content_consolidating", repov3.StageSucceeded, insightProgressTotal, insightProgressTotal, 0, "")
}

func (s *Service) loadSummaryPayload(ctx context.Context, projectID, runID int64) (*model.BidAnalysisV3Summary, *postprocessSummary, error) {
	var summary model.BidAnalysisV3Summary
	err := s.repo.DB().WithContext(ctx).Where("run_id=?", runID).First(&summary).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, &postprocessSummary{}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var payload postprocessSummary
	if err := json.Unmarshal([]byte(defaultJSON(summary.SummaryJSON)), &payload); err != nil {
		return nil, nil, fmt.Errorf("摘要数据损坏: %w", err)
	}
	return &summary, &payload, nil
}

func (s *Service) saveSummaryPayload(ctx context.Context, projectID, runID int64, existing *model.BidAnalysisV3Summary, payload *postprocessSummary) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if existing == nil {
		return s.repo.DB().WithContext(ctx).Create(&model.BidAnalysisV3Summary{ProjectID: projectID, RunID: runID, SummaryJSON: string(raw)}).Error
	}
	return s.repo.DB().WithContext(ctx).Model(&model.BidAnalysisV3Summary{}).Where("id=? AND run_id=?", existing.ID, runID).Update("summary_json", string(raw)).Error
}

// insightSources 记录推送给 bid-agent 的引用白名单，用于回包校验。
type insightSources struct {
	clauseIDs map[int64]bool
	fieldKeys map[string]bool
	// tableEvidence 推送过的无块 ID 证据（原文表格区域），按页码校验。
	tableEvidence map[int32]agentclient.TenderInsightEvidence
}

type insightFieldRow struct {
	FieldKey            string
	DisplayName         string
	CategoryKey         string
	ValueType           string
	Origin              string
	ExtractStatus       string
	ValueID             int64
	DisplayValue        string
	NormalizedValueJSON string
}

func (s *Service) buildInsightRequest(ctx context.Context, project *model.BidAnalysisV3Project, runID int64, overview string, drafts summaryRiskItems) (agentclient.TenderInsightRunRequest, *insightSources, error) {
	sources := &insightSources{clauseIDs: map[int64]bool{}, fieldKeys: map[string]bool{}, tableEvidence: map[int32]agentclient.TenderInsightEvidence{}}
	db := s.repo.DB().WithContext(ctx)

	var fieldRows []insightFieldRow
	if err := db.Table("bid_analysis_v3_field f").
		Select("f.field_key, f.display_name, f.category_key, f.value_type, f.origin, f.extract_status, COALESCE(v.id,0) value_id, COALESCE(v.display_value,'') display_value, COALESCE(v.normalized_value_json,'') normalized_value_json").
		Joins("LEFT JOIN bid_analysis_v3_field_value v ON v.id=f.current_value_id").
		Where("f.project_id=?", project.ID).Order("f.sort_order,f.id").Scan(&fieldRows).Error; err != nil {
		return agentclient.TenderInsightRunRequest{}, nil, err
	}
	valueIDs := make([]int64, 0, len(fieldRows))
	for _, row := range fieldRows {
		if row.ValueID > 0 {
			valueIDs = append(valueIDs, row.ValueID)
		}
	}
	fieldEvidence := map[int64][]agentclient.TenderInsightEvidence{}
	if len(valueIDs) > 0 {
		var evs []*model.BidAnalysisV3FieldValueEvidence
		if err := db.Where("field_value_id IN ?", valueIDs).Order("field_value_id,sort_order,id").Find(&evs).Error; err != nil {
			return agentclient.TenderInsightRunRequest{}, nil, err
		}
		for _, ev := range evs {
			if len(fieldEvidence[ev.FieldValueID]) >= insightEvidencePerItem {
				continue
			}
			item := agentclient.TenderInsightEvidence{BlockID: ev.BlockID, PageNo: ev.PageNo, Quote: truncateRunes(strings.TrimSpace(ev.Quote), insightQuoteChars)}
			fieldEvidence[ev.FieldValueID] = append(fieldEvidence[ev.FieldValueID], item)
			if ev.BlockID == 0 && ev.PageNo > 0 {
				sources.tableEvidence[ev.PageNo] = item
			}
		}
	}
	fields := make([]agentclient.TenderInsightField, 0, len(fieldRows))
	for _, row := range fieldRows {
		sources.fieldKeys[row.FieldKey] = true
		normalized := map[string]any{}
		if strings.TrimSpace(row.NormalizedValueJSON) != "" {
			_ = json.Unmarshal([]byte(row.NormalizedValueJSON), &normalized)
		}
		evidence := fieldEvidence[row.ValueID]
		if evidence == nil {
			evidence = []agentclient.TenderInsightEvidence{}
		}
		fields = append(fields, agentclient.TenderInsightField{
			FieldKey: row.FieldKey, DisplayName: row.DisplayName, CategoryKey: row.CategoryKey, ValueType: row.ValueType,
			Origin: row.Origin, ExtractStatus: row.ExtractStatus, DisplayValue: truncateRunes(row.DisplayValue, 1200),
			Normalized: normalized, Evidence: evidence,
		})
	}

	chapters, err := s.repo.Chapters(ctx, runID)
	if err != nil {
		return agentclient.TenderInsightRunRequest{}, nil, err
	}
	chapterTitle := make(map[int64]string, len(chapters))
	for _, ch := range chapters {
		chapterTitle[ch.ID] = strings.TrimSpace(ch.ChapterTitle)
	}
	var clauses []*model.BidAnalysisV3Clause
	if err := db.Where("project_id=? AND run_id=?", project.ID, runID).Order("chapter_id,sort_order,id").Find(&clauses).Error; err != nil {
		return agentclient.TenderInsightRunRequest{}, nil, err
	}
	clauseEvidence := map[int64][]agentclient.TenderInsightEvidence{}
	if len(clauses) > 0 {
		var evs []*model.BidAnalysisV3ClauseEvidence
		if err := db.Where("run_id=?", runID).Order("clause_id,sort_order,id").Find(&evs).Error; err != nil {
			return agentclient.TenderInsightRunRequest{}, nil, err
		}
		for _, ev := range evs {
			if len(clauseEvidence[ev.ClauseID]) >= insightEvidencePerItem {
				continue
			}
			item := agentclient.TenderInsightEvidence{BlockID: ev.BlockID, PageNo: ev.PageNo, Quote: truncateRunes(strings.TrimSpace(ev.Quote), insightQuoteChars)}
			clauseEvidence[ev.ClauseID] = append(clauseEvidence[ev.ClauseID], item)
			if ev.BlockID == 0 && ev.PageNo > 0 {
				sources.tableEvidence[ev.PageNo] = item
			}
		}
	}
	clauseItems := make([]agentclient.TenderInsightClause, 0, len(clauses))
	for _, cl := range clauses {
		sources.clauseIDs[cl.ID] = true
		evidence := clauseEvidence[cl.ID]
		if evidence == nil {
			evidence = []agentclient.TenderInsightEvidence{}
		}
		clauseItems = append(clauseItems, agentclient.TenderInsightClause{
			ID: cl.ID, Title: cl.Title, Content: truncateRunes(strings.TrimSpace(cl.Content), insightClauseChars),
			Importance: cl.Importance, ChapterTitle: chapterTitle[cl.ChapterID], Evidence: evidence,
		})
	}

	draftItems := make([]agentclient.TenderInsightDraftRisk, 0, len(drafts))
	for _, d := range drafts {
		draftItems = append(draftItems, agentclient.TenderInsightDraftRisk{Text: d.Text, Kind: d.Kind, Label: d.Label})
	}
	return agentclient.TenderInsightRunRequest{
		ProjectID: project.ID, RunID: runID, ProjectName: project.Name, Overview: truncateRunes(overview, 1500),
		Fields: fields, Clauses: clauseItems, DraftRisks: draftItems,
		Limits:         agentclient.TenderInsightLimits{MustRisks: insightMustRisks, WatchRisks: insightWatchRisks, Confirms: insightConfirms, MaxVerify: insightMaxVerify},
		MaxConcurrency: insightMaxConcurrency,
	}, sources, nil
}

// callInsightAgent 解析模型配置、确保检索索引就绪后调用 bid-agent。
func (s *Service) callInsightAgent(ctx context.Context, project *model.BidAnalysisV3Project, runID, userID int64, req agentclient.TenderInsightRunRequest) (summaryRiskItems, *summaryInsightMeta, error) {
	llmCtx := repollm.WithUserID(ctx, userID)
	cfg := repollm.ResolveConfig(llmCtx, llmFeatureConsolidate)
	if cfg == nil {
		return nil, nil, repollm.ErrLLMNotConfigured
	}
	req.LLMConfig = agentclient.LLMConfig{
		BaseURL: cfg.BaseURL, APIKey: cfg.APIKey, Model: cfg.Model, EndpointPath: cfg.EndpointPath,
		ContextWindowTokens: cfg.ContextWindowTokens, MaxOutputTokens: resolveMaxOutput(cfg.DefaultMaxTokens, 4096), Temperature: 0.1,
	}
	if emb, _, embErr := sysllm.GetInstance().ResolveEmbedding(ctx); embErr == nil && emb != nil && strings.TrimSpace(emb.APIKey) != "" {
		req.EmbeddingConfig = &agentclient.EmbeddingConfig{BaseURL: emb.BaseURL, APIKey: emb.APIKey, Model: emb.Model, EndpointPath: emb.EndpointPath, Dimensions: emb.Dimensions}
	}
	s.ensureInsightIndex(ctx, project, runID)
	progressCompleted := int32(0)
	advanceProgress := func(target int32) {
		if target <= progressCompleted {
			return
		}
		if target >= insightProgressTotal {
			target = insightProgressTotal - 1
		}
		progressCompleted = target
		_ = s.repo.SetStage(ctx, project.ID, runID, "content_consolidating", repov3.StageRunning, insightProgressTotal, progressCompleted, 0, "")
	}
	advanceProgress(1)

	release, err := s.acquireLLMPermit(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	callCtx, cancel := context.WithTimeout(ctx, insightAgentTimeout)
	defer cancel()
	s.deleteInsightTracesByRun(ctx, project.ID, runID)

	verifyDoneCount := int32(0)
	var resp *agentclient.TenderInsightRunResponse
	streamErr := agentclient.GetInstance().RunTenderInsightStream(
		callCtx,
		int64(project.UserCompanyID),
		project.UserID,
		req,
		func(evt agentclient.SSEEvent) error {
			switch evt.Event {
			case "agent_trace":
				var traceEvt agentclient.AgentTraceEventPayload
				if uErr := json.Unmarshal(evt.Data, &traceEvt); uErr == nil {
					s.recordInsightTrace(ctx, project.ID, runID, traceEvt)
					advanceProgress(insightTraceProgressStep(traceEvt.Node, traceEvt.Status, &verifyDoneCount))
				}
			case "result":
				var parsed agentclient.TenderInsightRunResponse
				if uErr := json.Unmarshal(evt.Data, &parsed); uErr != nil {
					return uErr
				}
				resp = &parsed
			case "error":
				var errPayload struct {
					Message string `json:"message"`
				}
				_ = json.Unmarshal(evt.Data, &errPayload)
				if strings.TrimSpace(errPayload.Message) != "" {
					return errors.New(errPayload.Message)
				}
				return errors.New("tender insight stream failed")
			}
			return nil
		},
	)
	if streamErr != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		// 兼容尚未升级的 bid-agent 实例：404 回退到非流式 /v1/tender-insight/run
		if strings.Contains(streamErr.Error(), "HTTP 404") {
			resp, err = agentclient.GetInstance().RunTenderInsight(callCtx, int64(project.UserCompanyID), project.UserID, req)
			if err != nil {
				return nil, nil, err
			}
		} else {
			return nil, nil, streamErr
		}
	}
	if resp == nil {
		return nil, nil, errors.New("tender insight stream completed without result")
	}
	items := make(summaryRiskItems, 0, len(resp.Risks)+len(resp.Confirms))
	for _, group := range [][]agentclient.TenderInsightItem{resp.Risks, resp.Confirms} {
		for _, it := range group {
			evidence := make([]summaryEvidence, 0, len(it.Evidence))
			for _, ev := range it.Evidence {
				evidence = append(evidence, summaryEvidence{BlockID: ev.BlockID, PageNo: ev.PageNo, Quote: ev.Quote})
			}
			items = append(items, summaryRiskItem{
				Text: it.Text, Kind: it.Kind, Label: it.Label, Title: it.Title, Impact: it.Impact, Action: it.Action,
				ClarifyQuestion: it.ClarifyQuestion, Severity: it.Severity, Source: it.Source,
				ClauseIDs: it.ClauseIDs, FieldKeys: it.FieldKeys, Evidence: evidence,
			})
		}
	}
	meta := &summaryInsightMeta{
		Mode: "agent", CandidateCount: resp.Stats.CandidateCount,
		DroppedCount: resp.Stats.DroppedCount, VerifiedCount: resp.Stats.VerifiedCount,
	}
	return items, meta, nil
}

// insightTraceProgressStep 将 bid-agent 洞察整编的实时节点事件映射到 1..9/10 的平滑阶段进度，
// 避免 content_consolidating 长时间停留在 90% 再一次性跳至 100%。
func insightTraceProgressStep(node, status string, verifyDone *int32) int32 {
	done := status == "done" || status == "warning" || status == "error"
	switch node {
	case "rule_checks":
		if done {
			return 2
		}
		return 1
	case "curate_risks":
		if done {
			return 4
		}
		return 3
	case "verify_item":
		if done && verifyDone != nil {
			*verifyDone++
			// 每核实 2 条向前推进 1 格，落在 5..7 区间
			step := int32(4) + (*verifyDone+1)/2
			if step > 7 {
				step = 7
			}
			return step
		}
		return 5
	case "prioritize":
		if done {
			return 8
		}
		return 7
	case "critic":
		if done {
			return 9
		}
		return 8
	default:
		return 0
	}
}

// ensureInsightIndex 整编核实依赖 idx_tender_blocks 全文检索：未同步当前运行时同步补建（尽力而为）。
func (s *Service) ensureInsightIndex(ctx context.Context, project *model.BidAnalysisV3Project, runID int64) {
	idxCtx, cancel := context.WithTimeout(ctx, insightIndexTimeout)
	defer cancel()
	status, err := agentclient.GetInstance().GetTenderBlocksStatus(idxCtx, int64(project.UserCompanyID), project.UserID, project.ID)
	if err == nil && status != nil && status.Indexed && status.RunID == runID {
		return
	}
	if _, err := s.SyncProjectTenderBlocks(idxCtx, project.ID, runID, true, false); err != nil {
		s.logger.Warnw("洞察整编前同步招标块索引失败，核实将仅依赖可用检索结果", "project_id", project.ID, "run_id", runID, "err", err)
	}
}

// validateInsightItems 对 bid-agent 回包做二次校验：引用白名单、证据回查原文块、必填项、数量上限与稳定键。
func (s *Service) validateInsightItems(ctx context.Context, runID int64, items summaryRiskItems, sources *insightSources) summaryRiskItems {
	blockIDs := make([]int64, 0)
	for _, item := range items {
		for _, ev := range item.Evidence {
			if ev.BlockID > 0 {
				blockIDs = append(blockIDs, ev.BlockID)
			}
		}
	}
	blocks := map[int64]*model.BidAnalysisV3DocumentBlock{}
	if len(blockIDs) > 0 {
		var rows []*model.BidAnalysisV3DocumentBlock
		if err := s.repo.DB().WithContext(ctx).Select("id, page_no, text, original_text, bbox_left, bbox_top, bbox_width, bbox_height").Where("run_id=? AND id IN ?", runID, blockIDs).Find(&rows).Error; err != nil {
			s.logger.Warnw("洞察整编证据回查失败，丢弃块级证据", "run_id", runID, "err", err)
		}
		for _, row := range rows {
			blocks[row.ID] = row
		}
	}
	out := make(summaryRiskItems, 0, len(items))
	for _, item := range items {
		if item.Kind != "risk" && item.Kind != "confirm" {
			continue
		}
		if item.Severity != "must" && item.Severity != "watch" {
			item.Severity = "watch"
		}
		if item.Source != "rule" && item.Source != "clause" && item.Source != "verified" {
			item.Source = "verified"
		}
		clauseIDs := make([]int64, 0, len(item.ClauseIDs))
		for _, id := range item.ClauseIDs {
			if sources.clauseIDs[id] {
				clauseIDs = append(clauseIDs, id)
			}
		}
		item.ClauseIDs = clauseIDs
		fieldKeys := make([]string, 0, len(item.FieldKeys))
		for _, key := range item.FieldKeys {
			if sources.fieldKeys[key] {
				fieldKeys = append(fieldKeys, key)
			}
		}
		item.FieldKeys = fieldKeys
		evidence := make([]summaryEvidence, 0, len(item.Evidence))
		seen := map[string]bool{}
		for _, ev := range item.Evidence {
			var resolved summaryEvidence
			switch {
			case ev.BlockID > 0:
				block := blocks[ev.BlockID]
				if block == nil {
					continue
				}
				text := strings.TrimSpace(block.Text)
				if text == "" {
					text = strings.TrimSpace(block.OriginalText)
				}
				resolved = summaryEvidence{BlockID: block.ID, PageNo: block.PageNo, Quote: truncateRunes(text, insightQuoteChars),
					BboxLeft: block.BboxLeft, BboxTop: block.BboxTop, BboxWidth: block.BboxWidth, BboxHeight: block.BboxHeight}
			case ev.PageNo > 0:
				table, ok := sources.tableEvidence[ev.PageNo]
				if !ok {
					continue
				}
				resolved = summaryEvidence{PageNo: table.PageNo, Quote: table.Quote}
			default:
				continue
			}
			sig := fmt.Sprintf("%d:%d", resolved.BlockID, resolved.PageNo)
			if seen[sig] || len(evidence) >= insightEvidencePerItem {
				continue
			}
			seen[sig] = true
			evidence = append(evidence, resolved)
		}
		item.Evidence = evidence
		item = cleanInsightText(item)
		if item.Title == "" || item.Text == "" {
			continue
		}
		if item.Kind == "risk" && len(item.Evidence) == 0 {
			continue
		}
		if item.Kind == "confirm" && item.ClarifyQuestion == "" {
			continue
		}
		out = append(out, item)
	}
	return capAndKeyInsightItems(out)
}

func cleanInsightText(item summaryRiskItem) summaryRiskItem {
	clean := func(v string, limit int) string {
		v = cornerQuoteReplacer.Replace(strings.TrimSpace(v))
		return truncateRunes(v, limit)
	}
	item.Title = clean(item.Title, 24)
	item.Label = clean(item.Label, 12)
	item.Text = clean(item.Text, 200)
	item.Impact = clean(item.Impact, 120)
	item.Action = clean(item.Action, 120)
	item.ClarifyQuestion = clean(item.ClarifyQuestion, 200)
	for i := range item.Evidence {
		item.Evidence[i].Quote = clean(item.Evidence[i].Quote, insightQuoteChars)
	}
	return item
}

// capAndKeyInsightItems 强制数量上限（必看风险 ≤5、关注 ≤5、待确认 ≤5），并按内容生成稳定键去重。
func capAndKeyInsightItems(items summaryRiskItems) summaryRiskItems {
	var must, watch, confirms summaryRiskItems
	seenKeys := map[string]bool{}
	for _, item := range items {
		item.Key = insightRiskKey(item)
		if seenKeys[item.Key] {
			continue
		}
		seenKeys[item.Key] = true
		switch {
		case item.Kind == "confirm":
			if len(confirms) < insightConfirms {
				confirms = append(confirms, item)
			}
		case item.Severity == "must" && len(must) < insightMustRisks:
			must = append(must, item)
		default:
			if len(watch) < insightWatchRisks {
				item.Severity = "watch"
				watch = append(watch, item)
			}
		}
	}
	out := make(summaryRiskItems, 0, len(must)+len(watch)+len(confirms))
	out = append(out, must...)
	out = append(out, watch...)
	out = append(out, confirms...)
	return out
}

// insightRiskKey 稳定键：类型 + 归一化标题（无标题时用正文）+ 绑定条款，重跑整编后同一事项键不变。
func insightRiskKey(item summaryRiskItem) string {
	basis := item.Title
	if strings.TrimSpace(basis) == "" {
		basis = item.Text
	}
	ids := append([]int64(nil), item.ClauseIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	raw := fmt.Sprintf("%s|%s|%v", item.Kind, strings.ToLower(riskKeyNormalizer.ReplaceAllString(basis, "")), ids)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:8])
}

// fallbackInsightItems bid-agent 不可用时的兜底：直接采用摘要草稿，风险均标为“关注”，不伪造证据与澄清问题。
func fallbackInsightItems(drafts summaryRiskItems) summaryRiskItems {
	items := make(summaryRiskItems, 0, len(drafts))
	for _, d := range drafts {
		kind := d.Kind
		if kind != "confirm" {
			kind = "risk"
		}
		text := truncateRunes(cornerQuoteReplacer.Replace(strings.TrimSpace(d.Text)), 200)
		if text == "" {
			continue
		}
		item := summaryRiskItem{
			Text: text, Kind: kind, Label: truncateRunes(cornerQuoteReplacer.Replace(d.Label), 12),
			Title: truncateRunes(text, 24), Severity: "watch", Source: "summary",
		}
		if kind == "confirm" {
			item.Severity = "must"
		}
		items = append(items, item)
	}
	return capAndKeyInsightItems(items)
}
