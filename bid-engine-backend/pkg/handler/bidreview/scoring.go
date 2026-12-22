package bidreview

import (
	"context"
	"encoding/json"
	"strings"

	"bid-engine/pkg/db/model"
)

// ================================================================
// 五维结论汇总、竞争力三段得分拆解与封标决策指标计算
// ================================================================

// dimensionStat 维度结论汇总
type dimensionStat struct {
	Dimension  string  `json:"dimension"`
	Label      string  `json:"label"`
	Total      int32   `json:"total"`
	Passed     int32   `json:"passed"`
	Warning    int32   `json:"warning"`
	Error      int32   `json:"error"`
	NotFound   int32   `json:"not_found"`
	NA         int32   `json:"na"`
	Pending    int32   `json:"pending"`
	ScoreTotal float64 `json:"score_total"`
	ScoreMax   float64 `json:"score_max"`
}

// consistencyMetrics 一致性健康度指标
type consistencyMetrics struct {
	CheckedCategories    int32 `json:"checked_categories"`
	TotalFacts           int32 `json:"total_facts"`
	ConflictCount        int32 `json:"conflict_count"`
	ArithmeticErrorCount int32 `json:"arithmetic_error_count"`
	ResidualCount        int32 `json:"residual_count"`
}

// coverageMetrics 审标覆盖度与可信度指标
type coverageMetrics struct {
	TotalPages         int32   `json:"total_pages"`
	TextPages          int32   `json:"text_pages"`
	ImageOnlyPages     int32   `json:"image_only_pages"`
	ImageOnlyPageNos   []int32 `json:"image_only_page_nos"`
	HighConfidenceRate float64 `json:"high_confidence_rate"`
	HITLWaitingCount   int32   `json:"hitl_waiting_count"`
}

// projectMetricsPayload 持久化在 bid_review_v2_project.metrics_json 中的扩展指标
type projectMetricsPayload struct {
	Consistency consistencyMetrics `json:"consistency"`
	Coverage    coverageMetrics    `json:"coverage"`
}

// decisionSummary 项目级封标决策汇总
type decisionSummary struct {
	Stats            []dimensionStat
	TotalItems       int64
	PassedItems      int64
	WarningItems     int64
	ErrorItems       int64
	TodoItems        int64
	BlockerCount     int32
	DeductionCount   int32
	AdvisoryCount    int32
	SealReadiness    string
	ScoringTotal     float64
	ScoringMax       float64
	ScoreSecured     float64
	ScoreRecoverable float64
	ScoreLost        float64
	Metrics          projectMetricsPayload
}

// summarizeDimensions 汇总各维度结论与评分
func summarizeDimensions(items []*model.BidReviewV2ChecklistItem, findings []*model.BidReviewV2Finding) []dimensionStat {
	findingByItem := make(map[int64]*model.BidReviewV2Finding, len(findings))
	for _, f := range findings {
		findingByItem[f.ChecklistItemID] = f
	}
	stats := make(map[string]*dimensionStat, len(Dimensions))
	order := make([]string, 0, len(Dimensions))
	for _, d := range Dimensions {
		stats[d] = &dimensionStat{Dimension: d, Label: dimensionLabelZH(d)}
		order = append(order, d)
	}
	for _, item := range items {
		st, ok := stats[item.Dimension]
		if !ok {
			st = &dimensionStat{Dimension: item.Dimension, Label: dimensionLabelZH(item.Dimension)}
			stats[item.Dimension] = st
			order = append(order, item.Dimension)
		}
		st.Total++
		finding := findingByItem[item.ID]
		status := ""
		if finding != nil {
			status = finding.Status
		}
		switch status {
		case FindingPass:
			st.Passed++
		case FindingWarning:
			st.Warning++
		case FindingError:
			st.Error++
		case FindingNA:
			st.NA++
		case "":
			st.Pending++
		default:
			st.NotFound++
		}
		if item.Dimension != DimensionCompetitiveness {
			continue
		}
		full := itemFullScore(item)
		if status == FindingNA || full <= 0 {
			continue
		}
		st.ScoreMax += full
		switch status {
		case FindingPass:
			st.ScoreTotal += full
		case FindingWarning:
			st.ScoreTotal += full * 0.5
		}
	}
	out := make([]dimensionStat, 0, len(order))
	for _, d := range order {
		if st, ok := stats[d]; ok {
			out = append(out, *st)
		}
	}
	return out
}

// itemFullScore 读取清单项满分（评分对标项）
func itemFullScore(item *model.BidReviewV2ChecklistItem) float64 {
	if item == nil || item.OriginJSON == "" {
		return 0
	}
	var meta originMeta
	if err := json.Unmarshal([]byte(item.OriginJSON), &meta); err != nil {
		return 0
	}
	return meta.FullScore
}

// computeScorecard 计算总分与满分
func computeScorecard(stats []dimensionStat) (float64, float64) {
	total, maxVal := 0.0, 0.0
	for _, st := range stats {
		total += st.ScoreTotal
		maxVal += st.ScoreMax
	}
	return total, maxVal
}

func dimensionLabelZH(dimension string) string {
	switch dimension {
	case DimensionCompliance:
		return "合规性"
	case DimensionConsistency:
		return "一致性"
	case DimensionCompleteness:
		return "完整性"
	case DimensionCompetitiveness:
		return "竞争力"
	case DimensionFormat:
		return "规范与版式"
	default:
		return dimension
	}
}

func isAlertStatus(status string) bool {
	return status == FindingError || status == FindingWarning || status == FindingNotFound
}

// computeDecisionSummary 纯内存计算封标红绿灯、三层风险计数、三段得分拆解、一致性与覆盖度指标（便于单测）。
func computeDecisionSummary(
	items []*model.BidReviewV2ChecklistItem,
	findings []*model.BidReviewV2Finding,
	remediations []*model.BidReviewV2Remediation,
	facts []*model.BidReviewV2FactLedger,
	bidPages []*model.BidReviewV2DocumentPage,
) decisionSummary {
	stats := summarizeDimensions(items, findings)
	scoreTotal, scoreMax := computeScorecard(stats)

	findingByItem := make(map[int64]*model.BidReviewV2Finding, len(findings))
	for _, f := range findings {
		findingByItem[f.ChecklistItemID] = f
	}
	remByItem := make(map[int64]*model.BidReviewV2Remediation, len(remediations))
	todoCnt := int64(0)
	for _, r := range remediations {
		remByItem[r.ChecklistItemID] = r
		if r.Status == RemediationTodo || r.Status == RemediationDoing {
			todoCnt++
		}
	}

	var (
		blockerCnt, deductionCnt, advisoryCnt int32
		scoreSecured, scoreRecoverable, scoreLost float64
		conflictCnt, arithErrCnt, residualCnt     int32
		highConfCnt, judgedCnt, hitlWaitingCnt    int32
	)

	for _, item := range items {
		if item.HITLStatus == HITLStatusWaitingInput {
			hitlWaitingCnt++
		}
		f := findingByItem[item.ID]
		status := ""
		if f != nil {
			status = f.Status
			judgedCnt++
			if strings.EqualFold(f.Confidence, "high") {
				highConfCnt++
			}
		}

		// 竞争力三段得分拆解
		if item.Dimension == DimensionCompetitiveness {
			full := itemFullScore(item)
			if full > 0 && status != FindingNA {
				switch status {
				case FindingPass:
					scoreSecured += full
				case FindingWarning:
					scoreRecoverable += full * 0.5
				case FindingNotFound:
					scoreRecoverable += full
				case FindingError:
					scoreLost += full
				}
			}
		}

		// 判断是否属于尚未闭环的告警项（人工复核“已通过”或整改“已完成/已忽略”视为闭环）
		rem := remByItem[item.ID]
		closed := item.ReviewStatus == CheckConfirmed || (rem != nil && (rem.Status == RemediationDone || rem.Status == RemediationIgnored))
		if isAlertStatus(status) && !closed {
			tier := strings.TrimSpace(item.RiskTier)
			if tier == "" {
				tier = defaultRiskTierForItem(item)
			}
			// 若 AI 判定明确为 error + high，则升级为 blocker；若仅 warning 且原层级为 blocker 则保留 blocker 提醒人工闭环
			if f != nil && f.Status == FindingError && strings.EqualFold(f.Severity, "high") && tier != RiskTierBlocker {
				tier = RiskTierBlocker
			}
			switch tier {
			case RiskTierBlocker:
				blockerCnt++
			case RiskTierAdvisory:
				advisoryCnt++
			default:
				deductionCnt++
			}
		}

		// 一致性与残留专项统计
		if isAlertStatus(status) {
			if item.Dimension == DimensionConsistency {
				conflictCnt++
				if item.ItemKey == "consistency:price_arithmetic" {
					arithErrCnt++
				}
				if item.ItemKey == "consistency:external_residual" {
					residualCnt++
				}
			}
			if item.ItemKey == "format:placeholder_residual" {
				residualCnt++
			}
		}
	}

	sealReadiness := SealReadinessReady
	if blockerCnt > 0 {
		sealReadiness = SealReadinessBlocked
	} else if deductionCnt > 0 {
		sealReadiness = SealReadinessCaution
	}

	// 事实账本类别统计
	catSet := map[string]struct{}{}
	for _, f := range facts {
		if strings.TrimSpace(f.FactCategory) != "" {
			catSet[f.FactCategory] = struct{}{}
		}
	}

	// 覆盖度统计
	var totalPages, textPages, imageOnlyPages int32
	imageOnlyNos := make([]int32, 0, 16)
	for _, p := range bidPages {
		totalPages++
		if len([]rune(strings.TrimSpace(p.Content))) < 12 {
			imageOnlyPages++
			if len(imageOnlyNos) < 20 {
				imageOnlyNos = append(imageOnlyNos, p.PageNo)
			}
		} else {
			textPages++
		}
	}
	highConfRate := 0.0
	if judgedCnt > 0 {
		highConfRate = round2(float64(highConfCnt) * 100.0 / float64(judgedCnt))
	}

	var total, passed, warning, errCount int64
	for _, st := range stats {
		total += int64(st.Total)
		passed += int64(st.Passed)
		warning += int64(st.Warning)
		errCount += int64(st.Error + st.NotFound)
	}

	return decisionSummary{
		Stats:            stats,
		TotalItems:       total,
		PassedItems:      passed,
		WarningItems:     warning,
		ErrorItems:       errCount,
		TodoItems:        todoCnt,
		BlockerCount:     blockerCnt,
		DeductionCount:   deductionCnt,
		AdvisoryCount:    advisoryCnt,
		SealReadiness:    sealReadiness,
		ScoringTotal:     round2(scoreTotal),
		ScoringMax:       round2(scoreMax),
		ScoreSecured:     round2(scoreSecured),
		ScoreRecoverable: round2(scoreRecoverable),
		ScoreLost:        round2(scoreLost),
		Metrics: projectMetricsPayload{
			Consistency: consistencyMetrics{
				CheckedCategories:    int32(len(catSet)),
				TotalFacts:           int32(len(facts)),
				ConflictCount:        conflictCnt,
				ArithmeticErrorCount: arithErrCnt,
				ResidualCount:        residualCnt,
			},
			Coverage: coverageMetrics{
				TotalPages:         totalPages,
				TextPages:          textPages,
				ImageOnlyPages:     imageOnlyPages,
				ImageOnlyPageNos:   imageOnlyNos,
				HighConfidenceRate: highConfRate,
				HITLWaitingCount:   hitlWaitingCnt,
			},
		},
	}
}

// buildScorecard 读取清单与判定，产出维度汇总（供 finalize 与详情接口复用）
func (s *svcImpl) buildScorecard(ctx context.Context, projectID int64) ([]dimensionStat, float64, float64, error) {
	items, err := s.repo.GetChecklistItems(ctx, projectID)
	if err != nil {
		return nil, 0, 0, err
	}
	findings, err := s.repo.GetLatestFindings(ctx, projectID)
	if err != nil {
		return nil, 0, 0, err
	}
	stats := summarizeDimensions(items, findings)
	total, maxVal := computeScorecard(stats)
	return stats, total, maxVal, nil
}

// recomputeProjectMetrics 重算全部封标决策指标并持久化至 bid_review_v2_project。
func (s *svcImpl) recomputeProjectMetrics(ctx context.Context, projectID int64) (*decisionSummary, error) {
	items, err := s.repo.GetChecklistItems(ctx, projectID)
	if err != nil {
		return nil, err
	}
	findings, err := s.repo.GetLatestFindings(ctx, projectID)
	if err != nil {
		return nil, err
	}
	remediations, _ := s.repo.GetRemediations(ctx, projectID)
	facts, _ := s.repo.ListFactLedger(ctx, projectID, "", "", 0)
	bidFiles, _ := s.repo.GetFilesByProjectAndType(ctx, projectID, "bid")
	bidPages, _, _ := s.loadBidPages(ctx, bidFiles)

	summary := computeDecisionSummary(items, findings, remediations, facts, bidPages)
	metricsRaw, _ := json.Marshal(summary.Metrics)
	if err := s.repo.UpdateProjectFields(ctx, projectID, map[string]interface{}{
		"total_items":       summary.TotalItems,
		"passed_items":      summary.PassedItems,
		"warning_items":     summary.WarningItems,
		"error_items":       summary.ErrorItems,
		"todo_items":        summary.TodoItems,
		"blocker_count":     summary.BlockerCount,
		"deduction_count":   summary.DeductionCount,
		"advisory_count":    summary.AdvisoryCount,
		"seal_readiness":    summary.SealReadiness,
		"scoring_total":     summary.ScoringTotal,
		"scoring_max":       summary.ScoringMax,
		"score_secured":     summary.ScoreSecured,
		"score_recoverable": summary.ScoreRecoverable,
		"score_lost":        summary.ScoreLost,
		"metrics_json":      string(metricsRaw),
	}); err != nil {
		return &summary, err
	}
	return &summary, nil
}

func parseProjectMetricsJSON(raw string) projectMetricsPayload {
	out := projectMetricsPayload{
		Coverage: coverageMetrics{ImageOnlyPageNos: []int32{}},
	}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out.Coverage.ImageOnlyPageNos == nil {
		out.Coverage.ImageOnlyPageNos = []int32{}
	}
	return out
}
