package bidreview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/repo/agentclient"
	bidreviewRepo "bid-engine/pkg/repo/bidreview"
	repoLLM "bid-engine/pkg/repo/llm"
	repoSysLLM "bid-engine/pkg/repo/sysllm"
)

// ================================================================
// LangGraph 审标判定执行与结果落库（原地替换旧 Go 批处理与单轮 Prompt）
// ================================================================

type verdictResult struct {
	Status     string
	Severity   string
	Reason     string
	Suggestion string
	Confidence string
	Engine     string
	Model      string
	LatencyMS  int64
}

// hitlInterruptPayload 持久化在 bid_review_v2_checklist_item.hitl_payload 中的挂起上下文
type hitlInterruptPayload struct {
	ThreadID        string  `json:"thread_id"`
	Reason          string  `json:"reason"`
	CheckedPages    []int32 `json:"checked_pages"`
	TentativeStatus string  `json:"tentative_status"`
	InterruptedAt   string  `json:"interrupted_at"`
}

// runAgentVerdictStage 调用 bid-agent POST /v1/review/run (SSE) 执行整项目智能取证与判定。
//
// 行为约定：
//   - 边消费 SSE 事件边落库（item_verdict → SaveVerdict；item_interrupted → SaveVerdict + 标注 waiting_input）；
//   - 高危项挂起不阻塞整篇流水线完成；
//   - 检测到 Redis 取消标记时立即取消 SSE context，通知 bid-agent 终止运行。
func (s *svcImpl) runAgentVerdictStage(ctx context.Context, proj *model.BidReviewV2Project) (int32, error) {
	items, err := s.repo.GetChecklistItems(ctx, proj.ID)
	if err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, fmt.Errorf("审核清单为空，无法判定")
	}

	llmCfg, embCfg, err := s.resolveAgentConfigs(ctx)
	if err != nil {
		return 0, err
	}

	itemByID := make(map[int64]*model.BidReviewV2ChecklistItem, len(items))
	agentItems := make([]agentclient.ReviewChecklistItemInput, 0, len(items))
	for _, item := range items {
		if item.Dimension == DimensionFormat || item.Dimension == DimensionConsistency {
			// 规范与版式由 format_scan 负责；一致性由 consistency_scan（算术引擎 + LangGraph 全书一致性图）负责
			continue
		}
		if item.Source == SourceUser {
			// 人工自定义项不进入自动 AI 判定，需要时可手动复检
			continue
		}
		itemByID[item.ID] = item
		agentItems = append(agentItems, buildReviewItemInput(item))
	}

	total := int32(len(agentItems))
	if total == 0 {
		return 0, nil
	}

	_ = s.repo.UpdateStageRun(ctx, proj.ID, bidreviewRepo.StageAgentVerdict, map[string]interface{}{
		"total": total, "completed": 0, "failed": 0, "progress": 0,
	})
	s.logger.Infow("LangGraph 智能取证与判定开始",
		"project_id", proj.ID, "items", total, "model", llmCfg.Model, "embedding_model", embCfg.Model)

	sseCtx, cancelSSE := context.WithCancel(ctx)
	defer cancelSSE()

	// 取消监听协程：用户点击取消后 2 秒内断开 SSE，立即通知 bid-agent 停止推理
	cancelDone := make(chan struct{})
	defer close(cancelDone)
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-cancelDone:
				return
			case <-sseCtx.Done():
				return
			case <-ticker.C:
				if s.isCancelled(ctx, proj.ID) {
					s.logger.Infow("检测到审核取消标记，主动断开 bid-agent SSE 流", "project_id", proj.ID)
					cancelSSE()
					return
				}
			}
		}
	}()

	var (
		done        int32
		interrupted int32
		failedCnt   int32
		firstErr    error
	)

	req := agentclient.ReviewRunRequest{
		ProjectID:       proj.ID,
		LLMConfig:       llmCfg,
		EmbeddingConfig: embCfg,
		Items:           agentItems,
		EnableHITL:      true,
		MaxConcurrency:  s.llmConcurrency,
	}

	streamErr := s.agentClient.RunReviewStream(
		sseCtx,
		int64(proj.UserCompanyID),
		proj.UserID,
		req,
		func(evt agentclient.SSEEvent) error {
			switch evt.Event {
			case "agent_trace":
				var traceEvt agentclient.AgentTraceEventPayload
				if uErr := json.Unmarshal(evt.Data, &traceEvt); uErr == nil {
					fallbackTitle := ""
					if it := itemByID[traceEvt.ItemID]; it != nil {
						fallbackTitle = it.Title
					}
					s.recordAgentTraceEvent(ctx, proj.ID, bidreviewRepo.StageAgentVerdict, traceEvt, fallbackTitle)
				}
			case "item_verdict":
				var payload agentclient.ReviewItemEventPayload
				if uErr := json.Unmarshal(evt.Data, &payload); uErr != nil {
					s.logger.Warnw("解析 item_verdict 事件失败", "project_id", proj.ID, "err", uErr)
					return nil
				}
				item := itemByID[payload.ItemID]
				if item == nil || payload.Verdict == nil {
					return nil
				}
				if pErr := s.persistAgentVerdict(ctx, proj, item, payload.Verdict, payload.Model, payload.LatencyMS, HITLStatusNone); pErr != nil {
					s.logger.Warnw("落库 item_verdict 失败", "project_id", proj.ID, "item_id", item.ID, "err", pErr)
					failedCnt++
					if firstErr == nil {
						firstErr = pErr
					}
					return nil
				}
				done++
			case "item_interrupted":
				var payload agentclient.ReviewItemEventPayload
				if uErr := json.Unmarshal(evt.Data, &payload); uErr != nil {
					s.logger.Warnw("解析 item_interrupted 事件失败", "project_id", proj.ID, "err", uErr)
					return nil
				}
				item := itemByID[payload.ItemID]
				if item == nil {
					return nil
				}
				if pErr := s.persistAgentInterrupted(ctx, proj, item, &payload); pErr != nil {
					s.logger.Warnw("落库 item_interrupted 失败", "project_id", proj.ID, "item_id", item.ID, "err", pErr)
					failedCnt++
					if firstErr == nil {
						firstErr = pErr
					}
					return nil
				}
				interrupted++
				done++
			case "item_error":
				var payload agentclient.ReviewItemEventPayload
				if uErr := json.Unmarshal(evt.Data, &payload); uErr == nil {
					s.logger.Warnw("单条审标项执行失败",
						"project_id", proj.ID, "item_id", payload.ItemID, "err", payload.Error)
					failedCnt++
					if firstErr == nil && payload.Error != "" {
						firstErr = fmt.Errorf("检查项 %d 判定失败: %s", payload.ItemID, payload.Error)
					}
				}
			case "progress":
				var prog struct {
					Total       int32 `json:"total"`
					Completed   int32 `json:"completed"`
					Interrupted int32 `json:"interrupted"`
					Failed      int32 `json:"failed"`
					Percent     int32 `json:"percent"`
				}
				if uErr := json.Unmarshal(evt.Data, &prog); uErr == nil {
					detail := fmt.Sprintf(`{"phase":"AI 取证判定中（%d/%d，待补充线索 %d）","interrupted":%d}`,
						prog.Completed, prog.Total, prog.Interrupted, prog.Interrupted)
					_ = s.repo.UpdateStageRun(ctx, proj.ID, bidreviewRepo.StageAgentVerdict, map[string]interface{}{
						"completed":   prog.Completed,
						"failed":      prog.Failed,
						"progress":    prog.Percent,
						"detail_json": detail,
					})
					_ = s.setParsingProgress(ctx, proj.ID, bidreviewRepo.StageAgentVerdict, prog.Percent,
						fmt.Sprintf("AI 智能取证判定 %d/%d", prog.Completed, prog.Total))
				}
			case "error":
				var errEvt struct {
					Message string `json:"message"`
				}
				_ = json.Unmarshal(evt.Data, &errEvt)
				return fmt.Errorf("bid-agent 审标流异常: %s", firstNonEmpty(errEvt.Message, string(evt.Data)))
			}
			return nil
		},
	)

	if streamErr != nil {
		if s.isCancelled(ctx, proj.ID) {
			return done, context.Canceled
		}
		if done == 0 {
			return 0, streamErr
		}
		s.logger.Warnw("审标 SSE 流提前中断（已落库部分结果）",
			"project_id", proj.ID, "done", done, "total", total, "err", streamErr)
		return done, streamErr
	}

	if failedCnt > 0 {
		s.logger.Warnw("部分检查项判定失败", "project_id", proj.ID, "failed", failedCnt, "done", done, "interrupted", interrupted, "err", firstErr)
	}
	if firstErr != nil && done == 0 {
		return done, firstErr
	}

	detail := fmt.Sprintf(`{"interrupted":%d,"failed":%d,"completed":%d,"total":%d}`,
		interrupted, failedCnt, done, total)
	_ = s.repo.UpdateStageRun(ctx, proj.ID, bidreviewRepo.StageAgentVerdict, map[string]interface{}{
		"total":       total,
		"completed":   done,
		"failed":      failedCnt,
		"progress":    100,
		"detail_json": detail,
	})
	return done, nil
}

// isDeepCheckItem 关键项走深核预算（max_steps=3）：高风险、否决项、资格/业绩、评分对标、报价/签章/一致性
func isDeepCheckItem(item *model.BidReviewV2ChecklistItem) bool {
	if item.Severity == "high" {
		return true
	}
	switch item.Category {
	case "否决项", "资格材料", "资格与业绩", "评分对标", "报价", "保证金", "签章", "一致性":
		return true
	}
	return false
}

func buildReviewItemInput(item *model.BidReviewV2ChecklistItem) agentclient.ReviewChecklistItemInput {
	return agentclient.ReviewChecklistItemInput{
		ID:               item.ID,
		ItemKey:          item.ItemKey,
		Dimension:        item.Dimension,
		Category:         item.Category,
		Title:            item.Title,
		Requirement:      item.Requirement,
		ExpectedEvidence: item.ExpectedEvidence,
		Severity:         normalizeSeverity(item.Severity, "medium"),
		TenderPage:       item.TenderPage,
		TenderQuote:      item.TenderQuote,
		IsDeep:           isDeepCheckItem(item),
	}
}

// resolveAgentConfigs 解析透传给 bid-agent 的用户级 Chat 模型与系统级 Embedding 模型配置。
func (s *svcImpl) resolveAgentConfigs(ctx context.Context) (agentclient.LLMConfig, agentclient.EmbeddingConfig, error) {
	chatCfg := repoLLM.ResolveConfig(ctx, llmFeatureVerdict)
	if chatCfg == nil {
		return agentclient.LLMConfig{}, agentclient.EmbeddingConfig{}, asNonRetryable(
			fmt.Errorf("尚未配置标书审核对话模型，请先前往“系统管理-模型配置”完成配置"),
		)
	}
	embCfg, err := s.resolveEmbeddingConfig(ctx)
	if err != nil {
		return agentclient.LLMConfig{}, agentclient.EmbeddingConfig{}, err
	}
	maxOut := s.reviewMaxOutput(ctx, llmFeatureVerdict)
	llmOut := agentclient.LLMConfig{
		BaseURL:             chatCfg.BaseURL,
		APIKey:              chatCfg.APIKey,
		Model:               chatCfg.Model,
		EndpointPath:        chatCfg.EndpointPath,
		ContextWindowTokens: chatCfg.ContextWindowTokens,
		MaxOutputTokens:     maxOut,
		Temperature:         0.1,
	}
	return llmOut, embCfg, nil
}

func (s *svcImpl) resolveEmbeddingConfig(ctx context.Context) (agentclient.EmbeddingConfig, error) {
	embCfg, _, err := s.sysllm.ResolveEmbedding(ctx)
	if err != nil {
		if errors.Is(err, repoSysLLM.ErrNoEmbeddingCandidate) {
			return agentclient.EmbeddingConfig{}, asNonRetryable(
				fmt.Errorf("尚未配置系统级向量模型（Embedding），请先前往“系统管理-系统模型配置”添加并测试向量模型"),
			)
		}
		return agentclient.EmbeddingConfig{}, fmt.Errorf("读取系统级向量模型配置失败: %w", err)
	}
	return agentclient.EmbeddingConfig{
		BaseURL:      embCfg.BaseURL,
		APIKey:       embCfg.APIKey,
		Model:        embCfg.Model,
		EndpointPath: embCfg.EndpointPath,
		Dimensions:   embCfg.Dimensions,
	}, nil
}

// persistAgentVerdict 将 bid-agent 返回的多源结构化结论事务落库（支持 tender / bid / material 独立证据）。
func (s *svcImpl) persistAgentVerdict(
	ctx context.Context,
	proj *model.BidReviewV2Project,
	item *model.BidReviewV2ChecklistItem,
	v *agentclient.ReviewVerdictDTO,
	modelName string,
	latencyMS int64,
	nextHITLStatus string,
) error {
	status, severity := normalizeVerdict(v.Status, v.Severity)
	result := verdictResult{
		Status:     status,
		Severity:   severity,
		Reason:     strings.TrimSpace(v.Reason),
		Suggestion: strings.TrimSpace(v.Suggestion),
		Confidence: normalizeConfidence(v.Confidence),
		Engine:     "langgraph",
		Model:      firstNonEmpty(strings.TrimSpace(modelName), s.reviewModelName(ctx, llmFeatureVerdict)),
		LatencyMS:  latencyMS,
	}

	extraEvidences := make([]*model.BidReviewV2Evidence, 0, len(v.Evidences))
	hasTenderInAgent := false
	for _, ev := range v.Evidences {
		side := strings.ToLower(strings.TrimSpace(ev.Side))
		if side != "bid" && side != "tender" && side != "material" {
			continue
		}
		if side == "tender" {
			hasTenderInAgent = true
			fileID := ev.FileID
			fileName := strings.TrimSpace(ev.FileName)
			if fileID <= 0 {
				fileID, fileName = s.tenderFileRef(ctx, proj.ID, tenderEvidenceFileID(item.OriginJSON, 0))
			}
			extraEvidences = append(extraEvidences, &model.BidReviewV2Evidence{
				ProjectID: proj.ID, Side: "tender", FileID: fileID, FileName: fileName,
				PageNo: ev.PageNo, Quote: truncateRunes(ev.Quote, 200),
			})
			continue
		}
		if side == "material" {
			extraEvidences = append(extraEvidences, &model.BidReviewV2Evidence{
				ProjectID: proj.ID, Side: "material", FileID: ev.FileID,
				FileName: firstNonEmpty(strings.TrimSpace(ev.FileName), "企业素材库"),
				PageNo:   0, Quote: truncateRunes(ev.Quote, 240),
			})
			continue
		}
		// side == "bid"（已由 bid-agent verify_citation 校验通过）
		extraEvidences = append(extraEvidences, &model.BidReviewV2Evidence{
			ProjectID: proj.ID, Side: "bid", FileID: ev.FileID,
			FileName: strings.TrimSpace(ev.FileName),
			PageNo:   ev.PageNo, Quote: truncateRunes(ev.Quote, 200),
		})
	}

	if err := s.persistVerdictCore(ctx, proj, item, result, !hasTenderInAgent, extraEvidences...); err != nil {
		return err
	}
	if nextHITLStatus == HITLStatusNone || nextHITLStatus == HITLStatusResumed {
		_ = s.repo.UpdateChecklistItem(ctx, item.ID, map[string]interface{}{
			"hitl_status":  nextHITLStatus,
			"hitl_payload": "",
		})
	}
	return nil
}

// persistAgentInterrupted 落库高危项非阻塞挂起态（保存暂定结论 + 标注 hitl_status="waiting_input"）。
func (s *svcImpl) persistAgentInterrupted(
	ctx context.Context,
	proj *model.BidReviewV2Project,
	item *model.BidReviewV2ChecklistItem,
	payload *agentclient.ReviewItemEventPayload,
) error {
	tentativeStatus := FindingWarning
	if payload.Verdict != nil {
		if err := s.persistAgentVerdict(ctx, proj, item, payload.Verdict, payload.Model, payload.LatencyMS, HITLStatusWaitingInput); err != nil {
			return err
		}
		tentativeStatus, _ = normalizeVerdict(payload.Verdict.Status, payload.Verdict.Severity)
	}
	hp := hitlInterruptPayload{
		ThreadID:        payload.ThreadID,
		Reason:          strings.TrimSpace(payload.Reason),
		CheckedPages:    payload.CheckedPages,
		TentativeStatus: tentativeStatus,
		InterruptedAt:   time.Now().Format(time.RFC3339),
	}
	raw, _ := json.Marshal(hp)
	return s.repo.UpdateChecklistItem(ctx, item.ID, map[string]interface{}{
		"hitl_status":  HITLStatusWaitingInput,
		"hitl_payload": string(raw),
	})
}

// persistVerdict 供暗标版式确定性扫描（format_scan.go）复用的判定落库封装。
func (s *svcImpl) persistVerdict(ctx context.Context, proj *model.BidReviewV2Project, item *model.BidReviewV2ChecklistItem, result verdictResult, extraEvidences ...*model.BidReviewV2Evidence) error {
	return s.persistVerdictCore(ctx, proj, item, result, true, extraEvidences...)
}

func (s *svcImpl) persistVerdictCore(
	ctx context.Context,
	proj *model.BidReviewV2Project,
	item *model.BidReviewV2ChecklistItem,
	result verdictResult,
	appendItemTender bool,
	extraEvidences ...*model.BidReviewV2Evidence,
) error {
	finding := &model.BidReviewV2Finding{
		ProjectID: proj.ID, ChecklistItemID: item.ID,
		Status: result.Status, Severity: firstNonEmpty(result.Severity, item.Severity),
		Reason: result.Reason, Suggestion: result.Suggestion,
		Confidence: firstNonEmpty(result.Confidence, "medium"),
		Engine:     firstNonEmpty(result.Engine, "langgraph"),
		Model:      result.Model, LatencyMS: result.LatencyMS,
	}
	evidences := make([]*model.BidReviewV2Evidence, 0, len(extraEvidences)+1)
	if appendItemTender && (item.TenderPage > 0 || strings.TrimSpace(item.TenderQuote) != "") {
		tenderFileID, tenderFileName := s.tenderFileRef(ctx, proj.ID, tenderEvidenceFileID(item.OriginJSON, 0))
		evidences = append(evidences, &model.BidReviewV2Evidence{
			ProjectID: proj.ID, Side: "tender", FileID: tenderFileID, FileName: tenderFileName,
			PageNo: item.TenderPage, Quote: truncateRunes(item.TenderQuote, 200),
		})
	}
	evidences = append(evidences, extraEvidences...)

	var remediation *model.BidReviewV2Remediation
	if result.Status == FindingError || result.Status == FindingWarning || result.Status == FindingNotFound {
		remediation = &model.BidReviewV2Remediation{
			ProjectID: proj.ID, ChecklistItemID: item.ID, FindingID: finding.ID,
			Dimension: item.Dimension, Title: item.Title,
			Suggestion: firstNonEmpty(result.Suggestion, result.Reason),
			Severity:   firstNonEmpty(result.Severity, item.Severity),
			Status:     RemediationTodo,
		}
	}
	return s.repo.SaveVerdict(ctx, finding, evidences, remediation)
}

// tenderFileRef 返回招标文件引用（用于证据定位）
func (s *svcImpl) tenderFileRef(ctx context.Context, projectID, preferredFileID int64) (int64, string) {
	files, err := s.repo.GetFilesByProjectAndType(ctx, projectID, "tender")
	if err != nil || len(files) == 0 {
		return 0, ""
	}
	for _, file := range files {
		if file.ID == preferredFileID {
			return file.ID, file.FileName
		}
	}
	return files[0].ID, files[0].FileName
}

// normalizeVerdict 归一化返回结论的 status/severity
func normalizeVerdict(status, severity string) (string, string) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "pass", "通过", "一致", "ok", "满足":
		return FindingPass, "low"
	case "na", "不适用", "不涉及":
		return FindingNA, "low"
	case "not_found", "未找到", "未找到依据":
		return FindingNotFound, normalizeSeverity(severity, "high")
	case "error", "失败", "不一致", "高风险", "fail", "不满足", "缺失":
		return FindingError, normalizeSeverity(severity, "high")
	default:
		return FindingWarning, normalizeSeverity(severity, "medium")
	}
}

func normalizeSeverity(sev, def string) string {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "high", "高":
		return "high"
	case "medium", "中":
		return "medium"
	case "low", "低":
		return "low"
	default:
		return def
	}
}

func normalizeConfidence(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "high":
		return "high"
	case "low":
		return "low"
	default:
		return "medium"
	}
}
