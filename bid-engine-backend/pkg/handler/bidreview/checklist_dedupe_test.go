package bidreview

import (
	"strings"
	"testing"

	"bid-engine/pkg/db/model"
)

func TestMergeSemanticChecklistItems(t *testing.T) {
	items := []*model.BidReviewV2ChecklistItem{
		{
			ItemKey: "preset:bid_security", Dimension: DimensionCompliance, Category: "保证金",
			Title: "投标保证金合规", Requirement: "招标要求的投标保证金：10万元。",
			ExpectedEvidence: "保证金缴纳凭证", Severity: "high", RiskTier: RiskTierBlocker, Source: SourcePreset,
		},
		{
			ItemKey: "preset:qualification", Dimension: DimensionCompleteness, Category: "资格材料",
			Title: "资格审查材料齐套与有效性", Requirement: "营业执照、资质证书等齐套提供。",
			Severity: "high", RiskTier: RiskTierBlocker, Source: SourcePreset,
		},
		{
			ItemKey: "field:business_license", Dimension: DimensionCompleteness, Category: "资格与业绩",
			Title: "资格/业绩要求核对：企业营业执照", Requirement: "招标要求：提供有效营业执照副本。",
			Severity: "high", RiskTier: RiskTierBlocker, Source: SourceAnalysis, TenderPage: 8,
		},
		{
			ItemKey: "material:m1", Dimension: DimensionCompleteness, Category: "材料齐套",
			Title: "材料齐套：投标保证金缴纳凭证", Requirement: "须由基本账户转出并附银行电子回单。",
			ExpectedEvidence: "基本户银行回单", Severity: "medium", RiskTier: RiskTierDeduction, Source: SourceAnalysis,
		},
		{
			ItemKey: "material:m2", Dimension: DimensionCompleteness, Category: "材料齐套",
			Title: "材料齐套：企业营业执照复印件", Requirement: "须加盖投标人公章。",
			Severity: "medium", RiskTier: RiskTierDeduction, Source: SourceAnalysis,
		},
		{
			ItemKey: "clause:c1", Dimension: DimensionCompliance, Category: "否决项",
			Title: "否决/实质性条款响应：不得转包或违法分包", Requirement: "中标后严禁转包。",
			Severity: "high", RiskTier: RiskTierBlocker, Source: SourceAnalysis, TenderPage: 15,
		},
		{
			ItemKey: "score:s1", Dimension: DimensionCompetitiveness, Category: "评分对标",
			Title: "评分对标：企业营业执照与资质荣誉", Requirement: "按资质等级打分。",
			Severity: "medium", RiskTier: RiskTierDeduction, Source: SourceAnalysis,
		},
	}

	merged := mergeSemanticChecklistItems(items)
	if len(merged) != 5 {
		t.Fatalf("expected 5 items after merging 2 material duplicates, got %d", len(merged))
	}

	byKey := make(map[string]*model.BidReviewV2ChecklistItem, len(merged))
	for _, it := range merged {
		byKey[it.ItemKey] = it
	}
	// material:m1 应合并进 preset:bid_security，且保留具体补充要求与高风险等级
	bs := byKey["preset:bid_security"]
	if bs == nil || bs.Severity != "high" || bs.RiskTier != RiskTierBlocker {
		t.Fatalf("unexpected bid_security item: %+v", bs)
	}
	if !strings.Contains(bs.Requirement, "基本账户转出") {
		t.Fatalf("expected merged requirement to preserve concrete constraint, got %q", bs.Requirement)
	}
	// material:m2 应合并进 field:business_license，且不误吞入 preset:qualification
	bl := byKey["field:business_license"]
	if bl == nil || !strings.Contains(bl.Requirement, "加盖投标人公章") {
		t.Fatalf("expected business_license to merge material:m2 requirement, got %+v", bl)
	}
	// 评分项与独立否决条款必须保留
	if byKey["score:s1"] == nil || byKey["clause:c1"] == nil || byKey["preset:qualification"] == nil {
		t.Fatalf("expected score, distinct clause, and preset:qualification to remain intact")
	}
}
