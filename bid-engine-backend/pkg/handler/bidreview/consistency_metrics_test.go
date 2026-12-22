package bidreview

import (
	"encoding/json"
	"math"
	"testing"

	"bid-engine/pkg/db/model"
)

func TestParseProcurementTableAndAddendumOverride(t *testing.T) {
	md := `| 序号 | 品目名称 | 规格与核心参数 | 数量 | 单位 | 星号标记 |
| --- | --- | --- | --- | --- | --- |
| 1 | 核心交换机 | ★背板带宽 >= 12.8Tbps | 4 | 台 | ★ |
| 2 | 下一代防火墙 | 吞吐量 >= 20Gbps | 2 | 台 | |`

	items := parseProcurementTable(md)
	if len(items) != 2 {
		t.Fatalf("expected 2 procurement items, got %d", len(items))
	}
	if !items[0].IsStar || items[0].Name != "核心交换机" || items[0].Quantity != "4" || items[0].Unit != "台" {
		t.Fatalf("unexpected item[0]: %+v", items[0])
	}
	if items[1].IsStar || items[1].Name != "下一代防火墙" {
		t.Fatalf("unexpected item[1]: %+v", items[1])
	}

	base := &analysisSnapshot{
		Fields: []snapshotField{
			{FileID: 1, Key: "total_ceiling_amount", DisplayName: "项目最高限价", Value: "500万元", Page: 3, Quote: "最高限价500万元"},
			{FileID: 1, Key: "delivery_period", DisplayName: "工期", Value: "90日历天", Page: 5, Quote: "工期90日历天"},
		},
		ProcurementItems: items,
	}
	rebuildBaseline(base, map[int64]string{1: "主招标.pdf"}, map[int64]string{1: "main"})

	addendum := &analysisSnapshot{
		Fields: []snapshotField{
			{FileID: 2, Key: "total_ceiling_amount", DisplayName: "项目最高限价", Value: "480万元", Page: 1, Quote: "最高限价调整为480万元"},
		},
		Clauses: []snapshotClause{
			{FileID: 2, Title: "工期变更说明", Content: "交付期调整为100日历天", Importance: "high", Page: 1, Quote: "交付期调整为100日历天"},
		},
	}
	overridden := applyAddendumToSnapshot(base, addendum, 2, "补遗1号.pdf")
	if overridden != 1 {
		t.Fatalf("expected 1 overridden baseline entry, got %d", overridden)
	}
	entry := base.Baseline["total_ceiling_amount"]
	if entry.Value != "480万元" || entry.FileRole != "addendum" || entry.FileID != 2 {
		t.Fatalf("unexpected overridden entry: %+v", entry)
	}
	if entry.OverriddenFrom == nil || entry.OverriddenFrom.Value != "500万元" {
		t.Fatalf("expected OverriddenFrom=500万元, got %+v", entry.OverriddenFrom)
	}
	if len(base.Clauses) == 0 || base.Clauses[0].FileID != 2 {
		t.Fatalf("expected addendum clause prepended")
	}
}

func TestParseChineseCurrencyAndArithmeticScan(t *testing.T) {
	cases := []struct {
		raw  string
		want float64
	}{
		{"人民币叁佰捌拾伍万元整", 3850000},
		{"人民币壹佰贰拾叁万肆仟伍佰陆拾柒元捌角玖分", 1234567.89},
		{"伍拾万零贰佰元整", 500200},
		{"壹亿零伍佰万元整", 105000000},
	}
	for _, tc := range cases {
		got, ok := parseChineseCurrency(tc.raw)
		if !ok || math.Abs(got-tc.want) > 0.01 {
			t.Fatalf("parseChineseCurrency(%q) = (%.2f, %v), want %.2f", tc.raw, got, ok, tc.want)
		}
	}

	tbl := StructuredTablePayload{
		PageNo:  12,
		Headers: []string{"序号", "品目名称", "数量", "单价（元）", "合价（元）"},
		Rows: [][]string{
			{"1", "核心交换机", "4", "12500.00", "48000.00"}, // 错：应为 50000.00
			{"2", "防火墙", "2", "30000.00", "60000.00"},
			{"合计", "投标总报价", "", "", "115000.00"}, // 错：48000+60000=108000
		},
	}
	tblRaw, _ := json.Marshal(tbl)
	blocks := []*model.BidReviewV2DocumentBlock{
		{FileID: 10, PageNo: 12, BlockType: "table", TableJSON: string(tblRaw)},
	}
	pages := []*model.BidReviewV2DocumentPage{
		{FileID: 10, PageNo: 3, Content: "开标一览表\n投标总价大写：人民币叁佰伍拾捌万元整\n小写：3,850,000.00元"},
	}
	files := map[int64]*model.BidReviewV2File{10: {ID: 10, FileName: "bid.pdf"}}
	snap := &analysisSnapshot{
		Baseline: map[string]snapshotBaselineEntry{
			"total_ceiling_amount": {Key: "total_ceiling_amount", Value: "300万元"},
		},
	}
	verdict, evs, report := runArithmeticScan(1, pages, blocks, files, snap)
	if verdict.Status != FindingError || verdict.Engine != "rule" {
		t.Fatalf("expected rule error verdict, got %+v", verdict)
	}
	if len(report.Issues) < 4 {
		t.Fatalf("expected row_mul + sum_mismatch + chinese_mismatch + exceed_ceiling (>=4 issues), got %d: %+v", len(report.Issues), report.Issues)
	}
	if len(evs) == 0 {
		t.Fatalf("expected arithmetic evidences")
	}
}

func TestUniversalFormatScans(t *testing.T) {
	files := map[int64]*model.BidReviewV2File{10: {ID: 10, FileName: "bid.pdf"}}
	pages := []*model.BidReviewV2DocumentPage{
		{FileID: 10, PageNo: 1, Content: "目录\n一、项目实施方案........5\n二、售后服务承诺........10"},
		{FileID: 10, PageNo: 2, Content: "   "},
		{FileID: 10, PageNo: 5, Content: "一、项目实施方案\n本项目由XXX公司承建，详见第X页。"},
		{FileID: 10, PageNo: 14, Content: "二、售后服务承诺\n我们提供三年免费质保服务，响应时间不超过2小时。"},
	}

	phVerdict, phEvs := scanPlaceholderResidual(pages, files, 1, 2026)
	if phVerdict.Status != FindingError || len(phEvs) == 0 {
		t.Fatalf("expected placeholder error, got %+v", phVerdict)
	}

	blankVerdict, blankEvs := scanBlankAndScanPages(pages, files, 1, len(pages))
	if blankVerdict.Status != FindingWarning || len(blankEvs) != 1 || blankEvs[0].PageNo != 2 {
		t.Fatalf("expected blank page P2 warning, got %+v, evs=%+v", blankVerdict, blankEvs)
	}

	tocVerdict, tocEvs := scanTocPageMatch(pages, files, 1)
	if tocVerdict.Status != FindingWarning || len(tocEvs) == 0 {
		t.Fatalf("expected TOC mismatch warning (P10 vs P14), got %+v", tocVerdict)
	}
}

func TestComputeDecisionSummaryAndSealReadiness(t *testing.T) {
	meta := func(score float64) string {
		b, _ := json.Marshal(originMeta{FullScore: score})
		return string(b)
	}
	items := []*model.BidReviewV2ChecklistItem{
		{ID: 1, Dimension: DimensionConsistency, ItemKey: "consistency:price_arithmetic", RiskTier: RiskTierBlocker, ReviewStatus: CheckPending},
		{ID: 2, Dimension: DimensionCompetitiveness, ItemKey: "score:1", RiskTier: RiskTierDeduction, OriginJSON: meta(52)},
		{ID: 3, Dimension: DimensionCompetitiveness, ItemKey: "score:2", RiskTier: RiskTierDeduction, OriginJSON: meta(12)},
		{ID: 4, Dimension: DimensionCompetitiveness, ItemKey: "score:3", RiskTier: RiskTierDeduction, OriginJSON: meta(6)},
		{ID: 5, Dimension: DimensionFormat, ItemKey: "format:toc_page_match", RiskTier: RiskTierAdvisory},
	}
	findings := []*model.BidReviewV2Finding{
		{ChecklistItemID: 1, Status: FindingError, Severity: "high", Confidence: "high"},
		{ChecklistItemID: 2, Status: FindingPass, Severity: "low", Confidence: "high"},
		{ChecklistItemID: 3, Status: FindingWarning, Severity: "medium", Confidence: "medium"},
		{ChecklistItemID: 4, Status: FindingError, Severity: "medium", Confidence: "high"},
		{ChecklistItemID: 5, Status: FindingWarning, Severity: "low", Confidence: "medium"},
	}
	pages := []*model.BidReviewV2DocumentPage{
		{PageNo: 1, Content: "正常投标正文页面内容足够长用于测试覆盖率统计"},
		{PageNo: 2, Content: ""},
	}
	facts := []*model.BidReviewV2FactLedger{
		{FactCategory: "price", FactKey: "bid_total_price", PageNo: 1},
		{FactCategory: "schedule", FactKey: "delivery_period", PageNo: 1},
	}

	s1 := computeDecisionSummary(items, findings, nil, facts, pages)
	if s1.SealReadiness != SealReadinessBlocked || s1.BlockerCount != 1 {
		t.Fatalf("expected blocked with 1 blocker, got readiness=%s blockers=%d", s1.SealReadiness, s1.BlockerCount)
	}
	if s1.ScoringTotal != 58 || s1.ScoringMax != 70 || s1.ScoreSecured != 52 || s1.ScoreRecoverable != 6 || s1.ScoreLost != 6 {
		t.Fatalf("unexpected score split: total=%.1f max=%.1f secured=%.1f rec=%.1f lost=%.1f",
			s1.ScoringTotal, s1.ScoringMax, s1.ScoreSecured, s1.ScoreRecoverable, s1.ScoreLost)
	}
	if s1.Metrics.Coverage.TotalPages != 2 || s1.Metrics.Coverage.ImageOnlyPages != 1 {
		t.Fatalf("unexpected coverage: %+v", s1.Metrics.Coverage)
	}

	// 人工复核关闭唯一 blocker 项后，封标状态应降级为 caution（仍有扣分项）
	items[0].ReviewStatus = CheckConfirmed
	s2 := computeDecisionSummary(items, findings, nil, facts, pages)
	if s2.BlockerCount != 0 || s2.SealReadiness != SealReadinessCaution {
		t.Fatalf("expected caution after closing blocker, got readiness=%s blockers=%d", s2.SealReadiness, s2.BlockerCount)
	}
}
