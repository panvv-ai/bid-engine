package bidreview

import (
	"testing"

	"bid-engine/pkg/db/model"
	bidreviewRepo "bid-engine/pkg/repo/bidreview"
)

func TestEightStagePipelineWeightsSumTo100(t *testing.T) {
	if len(bidreviewRepo.StageDefinitions) != 8 {
		t.Fatalf("expected 8 stages, got %d", len(bidreviewRepo.StageDefinitions))
	}
	var sum int32
	for _, def := range bidreviewRepo.StageDefinitions {
		sum += def.Weight
	}
	if sum != 100 {
		t.Fatalf("expected stage weights sum = 100, got %d", sum)
	}
	if bidreviewRepo.StageIndex(bidreviewRepo.StageConsistencyScan) != 3 {
		t.Fatalf("expected consistency_scan at index 3, got %d", bidreviewRepo.StageIndex(bidreviewRepo.StageConsistencyScan))
	}
	if bidreviewRepo.StageIndex(bidreviewRepo.StageAgentVerdict) != 4 {
		t.Fatalf("expected agent_verdict at index 4, got %d", bidreviewRepo.StageIndex(bidreviewRepo.StageAgentVerdict))
	}
	if bidreviewRepo.StageIndex("evidence_match") != -1 {
		t.Fatalf("legacy stage evidence_match should be removed")
	}
}

func TestIsTOCPage(t *testing.T) {
	if !isTOCPage(2, "目 录\n第一章 投标函……1\n第二章 资格证明……12") {
		t.Fatal("expected TOC page with 目录 to match")
	}
	if isTOCPage(25, "目录说明：本附件无目录页") {
		t.Fatal("page > 15 should not be treated as TOC")
	}
	if isTOCPage(3, "本公司严格响应招标文件各项要求，承诺按期交付。") {
		t.Fatal("normal body page should not be treated as TOC")
	}
}

func TestNormalizeVerdictAndDeepCheck(t *testing.T) {
	st, sev := normalizeVerdict("not_found", "high")
	if st != FindingNotFound || sev != "high" {
		t.Fatalf("unexpected normalizeVerdict(not_found): %s %s", st, sev)
	}
	st, sev = normalizeVerdict("pass", "high")
	if st != FindingPass || sev != "low" {
		t.Fatalf("pass verdict should force severity=low, got %s %s", st, sev)
	}
	if !isDeepCheckItem(&model.BidReviewV2ChecklistItem{Severity: "high"}) {
		t.Fatal("high severity item should be deep check")
	}
	if !isDeepCheckItem(&model.BidReviewV2ChecklistItem{Severity: "medium", Category: "资格与业绩"}) {
		t.Fatal("qualification/performance item should be deep check")
	}
	if isDeepCheckItem(&model.BidReviewV2ChecklistItem{Severity: "low", Category: "一般条款"}) {
		t.Fatal("low general item should not be deep check")
	}
}
