package bidgen

import (
	"testing"

	"bid-engine/pkg/db/model"
)

func TestGenerationCompletionExcludesRootAndFailures(t *testing.T) {
	nodes := []*model.BidGenOutline{
		{ID: 1, ParentID: 0, Source: "system_root", GenStatus: OutlineGenPending},
		{ID: 2, ParentID: 1, GenStatus: OutlineGenSucceeded},
		{ID: 3, ParentID: 1, GenStatus: OutlineGenFailed},
		{ID: 4, ParentID: 1, GenStatus: OutlineGenGenerating},
	}
	completed, total, pct := generationCompletion(nodes)
	if completed != 1 || total != 3 || pct != 33 {
		t.Fatalf("got completed=%d total=%d pct=%d", completed, total, pct)
	}
}

func TestDisplayProjectProgress(t *testing.T) {
	// 解析阶段沿用解析进度
	if got := displayProjectProgress(ProjectStatusParsing, 42, 0, 0); got != 42 {
		t.Fatalf("parsing progress = %d", got)
	}
	// 解析完成后存量 progress=100 不能冒充写作进度
	if got := displayProjectProgress(ProjectStatusDraft, 100, 0, 60); got != 0 {
		t.Fatalf("draft progress = %d", got)
	}
	// 生成中与列表、详情同一口径：向下取整，未全部完成不显示 100
	if got := displayProjectProgress(ProjectStatusGenerating, 0, 59, 60); got != 98 {
		t.Fatalf("generating progress = %d", got)
	}
	if got := displayProjectProgress(ProjectStatusSucceeded, 0, 60, 60); got != 100 {
		t.Fatalf("succeeded progress = %d", got)
	}
}
