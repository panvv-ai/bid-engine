package bidanalysisv3

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"bid-engine/pkg/db/model"
	repov3 "bid-engine/pkg/repo/bidanalysisv3"
)

func TestWarningSeverityNormalizationSeparatesDiagnostics(t *testing.T) {
	require.Equal(t, repov3.SeverityDiagnostic, repov3.NormalizeWarningSeverity("candidate_validation_failed", "warning"))
	require.Equal(t, repov3.SeverityDiagnostic, repov3.NormalizeWarningSeverity("dynamic_fields_ranked", "info"))
	require.Equal(t, repov3.SeverityCritical, repov3.NormalizeWarningSeverity("chapter_fallback", "critical"))
	require.Equal(t, "warning", repov3.NormalizeWarningSeverity("chapter_extract_failed", ""))
	require.False(t, repov3.IsCountedSeverity(repov3.SeverityDiagnostic))
	require.False(t, repov3.IsCountedSeverity("info"))
	require.True(t, repov3.IsCountedSeverity("warning"))

	rows := aggregateWarnings([]*model.BidAnalysisV3Warning{
		{ID: 1, Code: "candidate_validation_failed", Severity: "warning", GroupKey: "code:candidate_validation_failed", Message: "x"},
		{ID: 2, Code: "chapter_extract_failed", Severity: "critical", GroupKey: "llm", Message: "y"},
		{ID: 3, Code: "fixed_field_not_found_in_document", Severity: "info", GroupKey: "ff", Message: "z"},
	})
	require.Len(t, rows, 3)
	require.Equal(t, "user", rows[0].Audience)
	require.Equal(t, "notice", rows[1].Audience)
	require.Equal(t, "diagnostic", rows[2].Audience)
}

func TestInsightRiskKeyIsStableAcrossFormatting(t *testing.T) {
	a := summaryRiskItem{Kind: "risk", Title: "签字盖章不全即否决", ClauseIDs: []int64{3, 1}}
	b := summaryRiskItem{Kind: "risk", Title: " 签字盖章不全，即否决 ", ClauseIDs: []int64{1, 3}, Text: "不同正文"}
	require.Equal(t, insightRiskKey(a), insightRiskKey(b))
	c := summaryRiskItem{Kind: "confirm", Title: "签字盖章不全即否决", ClauseIDs: []int64{1, 3}}
	require.NotEqual(t, insightRiskKey(a), insightRiskKey(c))
}

func TestCapAndKeyInsightItemsEnforcesLimits(t *testing.T) {
	items := summaryRiskItems{}
	for i := 0; i < 8; i++ {
		items = append(items, summaryRiskItem{Kind: "risk", Severity: "must", Title: string(rune('A'+i)) + "风险", Text: "t"})
	}
	for i := 0; i < 7; i++ {
		items = append(items, summaryRiskItem{Kind: "confirm", Severity: "must", Title: string(rune('a'+i)) + "待确认", Text: "t", ClarifyQuestion: "q"})
	}
	out := capAndKeyInsightItems(items)
	must, watch, confirms := 0, 0, 0
	for _, item := range out {
		require.NotEmpty(t, item.Key)
		switch {
		case item.Kind == "confirm":
			confirms++
		case item.Severity == "must":
			must++
		default:
			watch++
		}
	}
	require.Equal(t, insightMustRisks, must)
	require.Equal(t, 3, watch, "超出必看上限的风险降为关注")
	require.Equal(t, insightConfirms, confirms)
}

func TestCleanInsightTextReplacesCornerQuotes(t *testing.T) {
	item := cleanInsightText(summaryRiskItem{Title: "「保证金」要求", Text: "『正文』", ClarifyQuestion: "请明确「金额」"})
	require.Equal(t, "“保证金”要求", item.Title)
	require.Equal(t, "“正文”", item.Text)
	require.NotContains(t, item.ClarifyQuestion, "「")
}

func TestFallbackInsightItemsUseDraftsWithoutFabricatedEvidence(t *testing.T) {
	out := fallbackInsightItems(summaryRiskItems{
		{Kind: "risk", Text: "逾期送达不予受理", Label: "废标风险"},
		{Kind: "confirm", Text: "获取时间结束早于开始", Label: "前后矛盾"},
		{Kind: "unknown", Text: "  "},
	})
	require.Len(t, out, 2)
	for _, item := range out {
		require.Equal(t, "summary", item.Source)
		require.Empty(t, item.Evidence)
		require.NotEmpty(t, item.Key)
	}
}

func TestSummaryRiskItemsDecodeKeepsInsightFields(t *testing.T) {
	var payload postprocessSummary
	raw := `{"overview":"o","key_points":[],"risks":[{"text":"t","kind":"confirm","label":"l","key":"k1","title":"x","clarify_question":"q","evidence":[{"block_id":1,"page_no":2}]}],"draft_risks":["旧版字符串风险"]}`
	require.NoError(t, json.Unmarshal([]byte(raw), &payload))
	require.Equal(t, "k1", payload.Risks[0].Key)
	require.Equal(t, "q", payload.Risks[0].ClarifyQuestion)
	require.Len(t, payload.Risks[0].Evidence, 1)
	require.Equal(t, "unknown", payload.DraftRisks[0].Kind)
	sanitized := sanitizeDraftRisks(payload.Risks)
	require.Empty(t, sanitized[0].Key)
	require.Empty(t, sanitized[0].Evidence)
}

func TestClauseCurationHelpers(t *testing.T) {
	require.Equal(t, normalizeClauseTitle("（一）投标保证金"), normalizeClauseTitle("投标保证金"))
	require.Equal(t, normalizeClauseTitle("第三条 资格要求"), normalizeClauseTitle("资格要求"))
	require.GreaterOrEqual(t, textSimilarity("投标人须提供近三年同类业绩不少于2项", "投标人须提供近三年同类项目业绩不少于2项"), clauseMergeSimilarity)
	require.Less(t, textSimilarity("投标保证金为人民币五万元", "合同签订后十日内支付预付款"), clauseMergeSimilarity)
	require.Equal(t, 5, highClauseCap(6))
	require.Equal(t, 13, highClauseCap(43))
	require.Equal(t, "high", normalizeImportance("critical"))

	existing := []*model.BidAnalysisV3ClauseEvidence{{ClauseID: 1, SourceKind: "text_block", BlockID: 10, PageNo: 2, SortOrder: 0}}
	all := append(existing, &model.BidAnalysisV3ClauseEvidence{ClauseID: 2, SourceKind: "text_block", BlockID: 10, PageNo: 2},
		&model.BidAnalysisV3ClauseEvidence{ClauseID: 2, SourceKind: "text_block", BlockID: 11, PageNo: 3})
	moved := dedupeClauseEvidence(1, all, existing)
	require.Len(t, moved, 1)
	require.Equal(t, int64(11), moved[0].BlockID)
	require.Equal(t, int64(1), moved[0].ClauseID)
	require.Equal(t, int32(1), moved[0].SortOrder)
}
