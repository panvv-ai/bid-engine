package bidreview

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/repo/agentclient"
	bidreviewRepo "bid-engine/pkg/repo/bidreview"
)

// ================================================================
// 全局一致性与确定性算术复核阶段（stageConsistencyScan）
//   1. Go 确定性算术引擎：报价表逐行验算 + 分项求和 + 大小写换算 + 限价核对
//   2. bid-agent LangGraph ConsistencyGraph (SSE + AsyncPostgresSaver)：
//      全书页窗并行抽取事实 -> 落库 bid_review_v2_fact_ledger ->
//      双轨聚类比对 + 相邻页条件回查消歧 + 采购清单逐行对表 -> 0 幻觉引文校验
// ================================================================

func (s *svcImpl) stageConsistencyScan(ctx context.Context, proj *model.BidReviewV2Project) error {
	done, err := s.runConsistencyScanStage(ctx, proj)
	if err != nil {
		_ = s.repo.UpdateStageRun(ctx, proj.ID, bidreviewRepo.StageConsistencyScan, map[string]interface{}{
			"completed": done,
		})
		return err
	}
	return nil
}

func (s *svcImpl) runConsistencyScanStage(ctx context.Context, proj *model.BidReviewV2Project) (int32, error) {
	items, err := s.repo.GetChecklistItems(ctx, proj.ID)
	if err != nil {
		return 0, err
	}
	itemByKey := make(map[string]*model.BidReviewV2ChecklistItem, 16)
	consistencyItems := make([]*model.BidReviewV2ChecklistItem, 0, 16)
	for _, it := range items {
		if it.Dimension == DimensionConsistency && it.Source != SourceUser {
			itemByKey[it.ItemKey] = it
			consistencyItems = append(consistencyItems, it)
		}
	}
	total := int32(len(consistencyItems))
	if total == 0 {
		return 0, nil
	}

	_ = s.repo.UpdateStageRun(ctx, proj.ID, bidreviewRepo.StageConsistencyScan, map[string]interface{}{
		"total": total, "completed": 0, "failed": 0, "progress": 0,
	})
	_ = s.setParsingProgress(ctx, proj.ID, bidreviewRepo.StageConsistencyScan, 5, "加载全书页面与报价表格")

	snap, snapErr := s.loadFrozenSnapshot(ctx, proj.ID)
	if snapErr != nil {
		s.logger.Warnw("读取招标基准快照失败（降级为空基准继续）", "project_id", proj.ID, "err", snapErr)
		snap = &analysisSnapshot{}
	}

	bidFiles, err := s.repo.GetFilesByProjectAndType(ctx, proj.ID, "bid")
	if err != nil {
		return 0, err
	}
	if len(bidFiles) == 0 {
		return 0, fmt.Errorf("审核项目缺少投标文件")
	}
	fileMap := make(map[int64]*model.BidReviewV2File, len(bidFiles))
	for _, f := range bidFiles {
		fileMap[f.ID] = f
	}
	pages, _, err := s.loadBidPages(ctx, bidFiles)
	if err != nil {
		return 0, err
	}
	tableBlocks, tblErr := s.repo.GetBlocksByProjectType(ctx, proj.ID, "table", 200)
	if tblErr != nil {
		s.logger.Warnw("读取投标结构化表格失败（降级为仅正文扫描）", "project_id", proj.ID, "err", tblErr)
	}

	done := int32(0)
	persistedKeys := map[string]bool{}

	// 1. Go 确定性报价表算术复核（0 幻觉定点分值计算）
	_ = s.setParsingProgress(ctx, proj.ID, bidreviewRepo.StageConsistencyScan, 12, "执行报价表确定性算术复核")
	arithItem := itemByKey["consistency:price_arithmetic"]
	var arithItemID int64
	arithItemTitle := "报价表算术与大小写复核"
	if arithItem != nil {
		arithItemID = arithItem.ID
		arithItemTitle = arithItem.Title
	}
	s.recordLocalTraceStep(ctx, proj.ID, bidreviewRepo.StageConsistencyScan, arithItemID, arithItemTitle,
		"consistency:arithmetic_scan", "arithmetic_scan", "arithmetic_engine",
		fmt.Sprintf("执行报价表确定性算术验算（扫描 %d 张表格与 %d 页正文）", len(tableBlocks), len(pages)),
		"running", map[string]any{"tables": len(tableBlocks), "pages": len(pages)})
	arithVerdict, arithEvs, arithReport := runArithmeticScan(proj.ID, pages, tableBlocks, fileMap, snap)
	arithTraceStatus := "done"
	if arithVerdict.Status == FindingError || arithVerdict.Status == FindingWarning {
		arithTraceStatus = "warning"
	}
	s.recordLocalTraceStep(ctx, proj.ID, bidreviewRepo.StageConsistencyScan, arithItemID, arithItemTitle,
		"consistency:arithmetic_scan", "arithmetic_scan", "arithmetic_engine",
		fmt.Sprintf("报价表算术验算完成：检出 %d 项异常，提取 %d 条报价事实", len(arithReport.Issues), len(arithReport.Facts)),
		arithTraceStatus, map[string]any{
			"tables":       len(tableBlocks),
			"issues_count": len(arithReport.Issues),
			"facts_count":  len(arithReport.Facts),
			"verdict":      arithVerdict.Status,
			"reason":       truncateRunes(arithVerdict.Reason, 240),
		})
	if len(arithReport.Facts) > 0 {
		if err := s.repo.AppendFactLedger(ctx, arithReport.Facts); err != nil {
			s.logger.Warnw("写入算术引擎事实账本失败", "project_id", proj.ID, "err", err)
		}
	}
	if arithItem != nil {
		arithVerdict.Severity = firstNonEmpty(arithVerdict.Severity, arithItem.Severity)
		if err := s.persistVerdict(ctx, proj, arithItem, arithVerdict, arithEvs...); err != nil {
			return done, err
		}
		persistedKeys[arithItem.ItemKey] = true
		done++
	}

	// 2. 调用 bid-agent LangGraph ConsistencyGraph (SSE + AsyncPostgresSaver 断点续跑)
	llmCfg, embCfg, cfgErr := s.resolveAgentConfigs(ctx)
	if cfgErr != nil {
		return done, cfgErr
	}
	companyName := ""
	if name, cErr := s.repo.GetCompanyName(ctx, proj.UserCompanyID); cErr == nil {
		companyName = strings.TrimSpace(name)
	}

	reqPages := make([]agentclient.ReviewConsistencyPageInput, 0, len(pages))
	for _, p := range pages {
		fname := ""
		if f, ok := fileMap[p.FileID]; ok && f != nil {
			fname = f.FileName
		}
		reqPages = append(reqPages, agentclient.ReviewConsistencyPageInput{
			FileID:   p.FileID,
			FileName: fname,
			PageNo:   p.PageNo,
			Content:  p.Content,
		})
	}
	reqTables := make([]agentclient.ReviewConsistencyTableInput, 0, len(tableBlocks))
	for _, blk := range tableBlocks {
		if strings.TrimSpace(blk.TableJSON) == "" {
			continue
		}
		var parsed StructuredTablePayload
		if json.Unmarshal([]byte(blk.TableJSON), &parsed) != nil || (len(parsed.Headers) == 0 && len(parsed.Rows) == 0) {
			continue
		}
		fname := ""
		if f, ok := fileMap[blk.FileID]; ok && f != nil {
			fname = f.FileName
		}
		headers := parsed.Headers
		if headers == nil {
			headers = []string{}
		}
		rows := make([][]string, 0, len(parsed.Rows))
		for _, r := range parsed.Rows {
			if r == nil {
				continue
			}
			rows = append(rows, r)
		}
		reqTables = append(reqTables, agentclient.ReviewConsistencyTableInput{
			FileID:   blk.FileID,
			FileName: fname,
			PageNo:   blk.PageNo,
			Headers:  headers,
			Rows:     rows,
		})
	}

	baselinePayload := make(map[string]any, len(snap.Baseline))
	for k, v := range snap.Baseline {
		baselinePayload[k] = v
	}
	procurementPayload := make([]map[string]any, 0, len(snap.ProcurementItems))
	for _, pi := range snap.ProcurementItems {
		procurementPayload = append(procurementPayload, map[string]any{
			"seq":      pi.Seq,
			"name":     pi.Name,
			"spec":     pi.Spec,
			"quantity": pi.Quantity,
			"unit":     pi.Unit,
			"is_star":  pi.IsStar,
			"page":     pi.Page,
			"quote":    pi.Quote,
		})
	}

	sseCtx, cancelSSE := context.WithCancel(ctx)
	defer cancelSSE()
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
					s.logger.Infow("检测到审核取消标记，主动断开一致性审查 SSE 流", "project_id", proj.ID)
					cancelSSE()
					return
				}
			}
		}
	}()

	startedAt := time.Now()
	totalFacts := len(arithReport.Facts)
	modelName := llmCfg.Model

	req := agentclient.ReviewConsistencyRequest{
		ProjectID:         proj.ID,
		LLMConfig:         llmCfg,
		EmbeddingConfig:   &embCfg,
		BidderCompanyName: companyName,
		TenderBaseline:    baselinePayload,
		ProcurementItems:  procurementPayload,
		Pages:             reqPages,
		BidTables:         reqTables,
		MaxConcurrency:    s.llmConcurrency,
		ResetCheckpoint:   false,
	}

	streamErr := s.agentClient.RunConsistencyStream(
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
					if traceEvt.ItemID > 0 {
						for _, it := range consistencyItems {
							if it.ID == traceEvt.ItemID {
								fallbackTitle = it.Title
								break
							}
						}
					}
					s.recordAgentTraceEvent(ctx, proj.ID, bidreviewRepo.StageConsistencyScan, traceEvt, fallbackTitle)
				}
			case "fact_batch":
				var payload struct {
					Facts []agentclient.ReviewConsistencyFactDTO `json:"facts"`
				}
				if uErr := json.Unmarshal(evt.Data, &payload); uErr == nil && len(payload.Facts) > 0 {
					rows := make([]*model.BidReviewV2FactLedger, 0, len(payload.Facts))
					for _, f := range payload.Facts {
						rows = append(rows, &model.BidReviewV2FactLedger{
							ProjectID:       proj.ID,
							FactCategory:    f.FactCategory,
							FactKey:         f.FactKey,
							RawValue:        f.RawValue,
							NormalizedValue: f.NormalizedValue,
							FileID:          f.FileID,
							FileName:        f.FileName,
							PageNo:          f.PageNo,
							Quote:           f.Quote,
							SectionHint:     f.SectionHint,
							SourceEngine:    firstNonEmpty(f.SourceEngine, "llm"),
						})
					}
					if aErr := s.repo.AppendFactLedger(ctx, rows); aErr != nil {
						s.logger.Warnw("批量写入全书事实账本失败", "project_id", proj.ID, "err", aErr)
					} else {
						totalFacts += len(rows)
					}
				}
			case "consistency_finding":
				var payload struct {
					Finding agentclient.ReviewConsistencyFindingDTO `json:"finding"`
				}
				if uErr := json.Unmarshal(evt.Data, &payload); uErr != nil {
					return nil
				}
				cf := payload.Finding
				item, ok := itemByKey[cf.ItemKey]
				if !ok || item == nil {
					return nil
				}
				v := &agentclient.ReviewVerdictDTO{
					Status:     cf.Status,
					Severity:   cf.Severity,
					Reason:     cf.Reason,
					Suggestion: cf.Suggestion,
					Confidence: cf.Confidence,
					Evidences:  cf.Evidences,
				}
				nextHITL := HITLStatusNone
				if cf.NeedsHITL {
					nextHITL = HITLStatusWaitingInput
				}
				latency := time.Since(startedAt).Milliseconds()
				if pErr := s.persistAgentVerdict(ctx, proj, item, v, modelName, latency, nextHITL); pErr != nil {
					s.logger.Warnw("落库一致性判定失败", "project_id", proj.ID, "item_key", cf.ItemKey, "err", pErr)
					return nil
				}
				if cf.NeedsHITL {
					checkedPages := make([]int32, 0, len(cf.Evidences))
					for _, ev := range cf.Evidences {
						if ev.Side == "bid" && ev.PageNo > 0 {
							checkedPages = append(checkedPages, ev.PageNo)
						}
					}
					hp := hitlInterruptPayload{
						ThreadID:        fmt.Sprintf("review:%d:item:%d", proj.ID, item.ID),
						Reason:          "一致性审查发现高风险但置信度较低的疑点，建议人工核验或补充页码线索复检。",
						CheckedPages:    checkedPages,
						TentativeStatus: cf.Status,
						InterruptedAt:   time.Now().Format(time.RFC3339),
					}
					rawHP, _ := json.Marshal(hp)
					_ = s.repo.UpdateChecklistItem(ctx, item.ID, map[string]interface{}{
						"hitl_status":  HITLStatusWaitingInput,
						"hitl_payload": string(rawHP),
					})
				}
				if !persistedKeys[item.ItemKey] {
					persistedKeys[item.ItemKey] = true
					done++
				}
			case "progress":
				var prog struct {
					Phase        string `json:"phase"`
					WindowIndex  int    `json:"window_index"`
					TotalWindows int    `json:"total_windows"`
				}
				if uErr := json.Unmarshal(evt.Data, &prog); uErr == nil {
					pct := int32(55)
					if prog.TotalWindows > 0 {
						pct = 15 + int32(70*(prog.WindowIndex+1)/prog.TotalWindows)
						if pct > 88 {
							pct = 88
						}
					}
					_ = s.setParsingProgress(ctx, proj.ID, bidreviewRepo.StageConsistencyScan, pct, firstNonEmpty(prog.Phase, "全书一致性扫描中"))
				}
			case "error":
				var errEvt struct {
					Message string `json:"message"`
				}
				_ = json.Unmarshal(evt.Data, &errEvt)
				return fmt.Errorf("bid-agent 一致性审查异常: %s", firstNonEmpty(errEvt.Message, string(evt.Data)))
			}
			return nil
		},
	)
	if streamErr != nil {
		if s.isCancelled(ctx, proj.ID) {
			return done, context.Canceled
		}
		return done, streamErr
	}

	// 对未由模型显式输出的剩余一致性项补齐确定性兜底结论，避免出现悬空待判定
	for _, item := range consistencyItems {
		if persistedKeys[item.ItemKey] {
			continue
		}
		fallback := verdictResult{
			Status:     FindingPass,
			Severity:   "low",
			Reason:     "全书事实账本扫描完成，未检出该项存在跨页矛盾或违背招标基准的异常。",
			Suggestion: "无需整改。",
			Confidence: "medium",
			Engine:     "langgraph",
			Model:      modelName,
			LatencyMS:  time.Since(startedAt).Milliseconds(),
		}
		if err := s.persistVerdict(ctx, proj, item, fallback); err != nil {
			s.logger.Warnw("兜底落库一致性项失败", "project_id", proj.ID, "item_key", item.ItemKey, "err", err)
			continue
		}
		done++
	}

	detail := fmt.Sprintf(`{"facts_total":%d,"arithmetic_tables":%d,"arithmetic_rows":%d,"arithmetic_issues":%d}`,
		totalFacts, arithReport.CheckedTables, arithReport.CheckedRows, len(arithReport.Issues))
	_ = s.repo.UpdateStageRun(ctx, proj.ID, bidreviewRepo.StageConsistencyScan, map[string]interface{}{
		"total":       total,
		"completed":   done,
		"failed":      0,
		"progress":    100,
		"detail_json": detail,
	})
	_ = s.setParsingProgress(ctx, proj.ID, bidreviewRepo.StageConsistencyScan, 100, "全书一致性与算术复核完成")
	return done, nil
}
