package bidgen

import (
	"encoding/json"
	"strings"
	"testing"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/repo/agentclient"
)

func TestDeriveCompanyShortNames(t *testing.T) {
	got := deriveCompanyShortNames("星河智联信息技术有限公司")
	found := false
	for _, item := range got {
		if item == "星河智联" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected core short name 星河智联 in %v", got)
	}
}

func TestContainsAnonymousSignal(t *testing.T) {
	if !containsAnonymousSignal("本项目技术部分采用暗标评审，不得出现投标人名称") {
		t.Fatal("expected anonymous signal to be detected")
	}
	if containsAnonymousSignal("本项目采用非暗标评审") {
		t.Fatal("expected non-anonymous phrase to be ignored")
	}
}

func TestBuildChapterEvidenceAndRenderChapter(t *testing.T) {
	allScoring := []scoringRow{
		{Ref: "S1", Index: "1", Item: "信息安全认证", Score: "5分", Standard: "提供有效 ISO27001 证书"},
	}
	agentMats := []agentclient.BidGenMaterialCard{
		{
			Ref:          "M1",
			MaterialID:   42,
			MaterialType: "qualification",
			Name:         "ISO27001 信息安全管理体系认证",
			HasImages:    true,
			ImageMeta: []agentclient.BidGenMaterialImageMeta{
				{ImageID: 7, Name: "ISO27001 证书扫描件", ObjectKey: "materials/iso27001.png"},
			},
		},
	}

	ev := buildChapterEvidenceFromAgent(allScoring, []string{"S1"}, agentMats)
	if len(ev.Scoring) != 1 || ev.Scoring[0].Ref != "S1" {
		t.Fatalf("expected S1 scoring row, got %+v", ev.Scoring)
	}
	nodes, figures := renderChapter("我方持有有效的 ISO27001 认证。\n\n[[图:M1]]", ev, 2, []string{"M1"})
	if len(figures) != 1 {
		t.Fatalf("expected 1 rendered figure, got %d", len(figures))
	}
	if figures[0].Number != "图 2-1" || figures[0].MaterialID != 42 {
		t.Fatalf("unexpected figure metadata: %+v", figures[0])
	}
	hasImage := false
	for _, n := range nodes {
		if n.Type == "image" {
			hasImage = true
			break
		}
	}
	if !hasImage {
		t.Fatal("expected ProseMirror image node to be rendered")
	}
}

func TestRenderChapterAnonymousSuppressesAllImages(t *testing.T) {
	agentMats := []agentclient.BidGenMaterialCard{
		{
			Ref:          "M1",
			MaterialID:   42,
			MaterialType: "qualification",
			Name:         "营业执照",
			HasImages:    true,
			ImageMeta: []agentclient.BidGenMaterialImageMeta{
				{ImageID: 7, Name: "营业执照扫描件", ObjectKey: "materials/license.png"},
			},
		},
	}
	ev := buildChapterEvidenceFromAgent(nil, nil, agentMats)
	// 即使正文中包含 [[图:M1]] 且 pendingRefs 传入 M1，暗标模式(allowImages=false)也绝不能渲染图片
	nodes, figures := renderChapterWithOptions("我方具备合法经营资质。\n\n[[图:M1]]", ev, 1, []string{"M1"}, false)
	if len(figures) != 0 {
		t.Fatalf("expected 0 figures in anonymous mode, got %d", len(figures))
	}
	for _, n := range nodes {
		if n.Type == "image" {
			t.Fatalf("unexpected image node in anonymous mode: %+v", n)
		}
	}
}

func TestMergeChapterPersistsReplacedBodyAndPreservesSiblings(t *testing.T) {
	skeleton := pmNode{
		Type: "doc",
		Content: []pmNode{
			headingNode(2, 101, "第一章 项目概述"),
			paragraphNode(),
			headingNode(2, 102, "第二章 技术方案"),
			paragraphNode(),
		},
	}
	rawDoc, err := json.Marshal(skeleton)
	if err != nil {
		t.Fatalf("marshal skeleton: %v", err)
	}
	segment := []pmNode{
		headingNode(2, 101, "第一章 项目概述"),
		paragraphNode(textNode("这是第一章正式生成的投标正文内容。")),
	}
	merged, err := mergeChapter(string(rawDoc), segment)
	if err != nil {
		t.Fatalf("mergeChapter failed: %v", err)
	}
	if !strings.Contains(merged, "这是第一章正式生成的投标正文内容。") {
		t.Fatalf("expected merged doc to contain generated body, got: %s", merged)
	}
	if !strings.Contains(merged, "第二章 技术方案") {
		t.Fatalf("expected sibling heading to be preserved, got: %s", merged)
	}
	extracted := extractChapterBodyTextFromDoc(merged, 101)
	if extracted != "这是第一章正式生成的投标正文内容。" {
		t.Fatalf("expected extracted body to match, got %q", extracted)
	}
}

func TestMaterialRefRecordsUsesCompositeKey(t *testing.T) {
	proj := &model.BidGenProject{ID: 20}
	cards := []materialCard{
		{Ref: "M1", ID: 3, Type: "qualification", Name: "ISO证书"},
		{Ref: "M2", ID: 3, Type: "performance", Name: "历史业绩"},
	}
	figures := []chapterFigure{
		{MaterialID: 3, MaterialType: "qualification", ImageID: 99, ObjectKey: "materials/q3.png"},
	}
	refs := materialRefRecords(proj, 101, cards, figures)
	if len(refs) != 2 {
		t.Fatalf("expected 2 material refs, got %d", len(refs))
	}
	if !refs[0].Inserted || refs[0].FileURL != "materials/q3.png" {
		t.Fatalf("expected qualification #3 to be marked inserted, got %+v", refs[0])
	}
	if refs[1].Inserted || refs[1].FileURL != "" {
		t.Fatalf("expected performance #3 NOT to collide with qualification #3, got %+v", refs[1])
	}
}

func TestRenderChapterWithGapOptionsBlocksDuplicateAndRendersPlaceholder(t *testing.T) {
	agentMats := []agentclient.BidGenMaterialCard{
		{
			Ref:          "M1",
			MaterialID:   1,
			MaterialType: "qualification",
			Name:         "营业执照",
			HasImages:    true,
			ImageMeta: []agentclient.BidGenMaterialImageMeta{
				{ImageID: 10, Name: "营业执照扫描件", ObjectKey: "materials/lic.png"},
			},
		},
	}
	agentPlaceholders := []agentclient.BidGenPlaceholderCard{
		{
			PlaceholderID: "P1",
			NeedID:        "N2",
			NeedKey:       "qualification:iso27001",
			Name:          "ISO27001 信息安全认证证书",
			MaterialType:  "qualification",
			Reason:        "评分项 S2 要求提供有效证书",
			Necessity:     "required",
			NeedImage:     true,
		},
	}
	ev := buildChapterEvidenceFromAgent(nil, nil, agentMats, agentPlaceholders...)

	// M1 在 already_placed_refs 中，即使正文写了 [[图:M1]] 也绝不能重复渲染；[[待补:P1]] 应渲染为 materialPlaceholder 节点
	nodes, figures := renderChapterWithGapOptions(
		"营业执照详见第一章。\n\n[[图:M1]]\n\n安全认证待补充。\n\n[[待补:P1]]",
		ev,
		2,
		nil,
		[]string{"M1"},
		true,
	)
	if len(figures) != 0 {
		t.Fatalf("expected 0 figures when M1 is blocked as already placed, got %d", len(figures))
	}
	hasPlaceholder := false
	for _, n := range nodes {
		if n.Type == "image" {
			t.Fatalf("unexpected duplicate image rendered: %+v", n)
		}
		if n.Type == "materialPlaceholder" {
			hasPlaceholder = true
			if n.Attrs["placeholderId"] != "P1" || n.Attrs["name"] != "ISO27001 信息安全认证证书" {
				t.Fatalf("unexpected placeholder attrs: %+v", n.Attrs)
			}
		}
	}
	if !hasPlaceholder {
		t.Fatal("expected materialPlaceholder node to be rendered")
	}
}

func TestAllocateChapterWordsWithSpecs(t *testing.T) {
	nodes := []*model.BidGenOutline{
		{ID: 1, ParentID: 0, Level: 1, Title: "第一章 商务文件", SortOrder: 100},
		{ID: 2, ParentID: 1, Level: 2, Title: "1.1 投标函", SortOrder: 100, IsRequiredFile: true},
		{ID: 3, ParentID: 1, Level: 2, Title: "1.2 营业执照与资质证明", SortOrder: 200, IsRequiredFile: true},
		{ID: 4, ParentID: 0, Level: 1, Title: "第二章 技术方案", SortOrder: 200},
		{ID: 5, ParentID: 4, Level: 2, Title: "2.1 系统总体架构设计", SortOrder: 100},
		{ID: 6, ParentID: 4, Level: 2, Title: "2.2 安全合规方案", SortOrder: 200},
		{ID: 7, ParentID: 4, Level: 2, Title: "2.3 实施部署方案", SortOrder: 300},
		{ID: 8, ParentID: 4, Level: 2, Title: "2.4 运维保障方案", SortOrder: 400},
		{ID: 9, ParentID: 4, Level: 2, Title: "2.5 培训计划", SortOrder: 500},
		{ID: 10, ParentID: 4, Level: 2, Title: "2.6 项目管理概述", SortOrder: 600},
	}
	specs := map[int64]*model.BidGenOutlineSpec{
		2:  {OutlineID: 2, ChapterType: "format_form", ScoreWeight: 0},
		3:  {OutlineID: 3, ChapterType: "qualification_proof", ScoreWeight: 4},
		5:  {OutlineID: 5, ChapterType: "technical_proposal", ScoreWeight: 18},
		6:  {OutlineID: 6, ChapterType: "technical_proposal", ScoreWeight: 12},
		7:  {OutlineID: 7, ChapterType: "technical_proposal", ScoreWeight: 10},
		8:  {OutlineID: 8, ChapterType: "commercial_service", ScoreWeight: 8},
		9:  {OutlineID: 9, ChapterType: "commercial_service", ScoreWeight: 4},
		10: {OutlineID: 10, ChapterType: "overview", ScoreWeight: 2},
	}
	targets := allocateChapterWordsWithSpecs(nodes, specs, LengthStandard)
	if targets[2] != 350 {
		t.Fatalf("expected format_form fixed at 350 words, got %d", targets[2])
	}
	if targets[3] != 450 {
		t.Fatalf("expected qualification_proof fixed at 450 words, got %d", targets[3])
	}
	if targets[5] <= targets[10] {
		t.Fatalf("expected high-score technical_proposal (%d) > low-score overview (%d)", targets[5], targets[10])
	}
	draftTargets := allocateChapterWordsWithSpecs(nodes, specs, LengthDraft)
	if draftTargets[5] >= targets[5] {
		t.Fatalf("expected draft tier (%d) < standard tier (%d)", draftTargets[5], targets[5])
	}
}

func TestParseInlineNodesAndCaptionRenumbering(t *testing.T) {
	inlines := parseInlineNodes("核心指标：**99.99% 可用性** 与 __零数据丢失__。")
	boldCount := 0
	for _, n := range inlines {
		for _, m := range n.Marks {
			if m.Type == "bold" {
				boldCount++
			}
		}
	}
	if boldCount != 2 {
		t.Fatalf("expected 2 bold inline spans, got %d: %+v", boldCount, inlines)
	}

	doc := pmNode{
		Type: "doc",
		Content: []pmNode{
			headingNode(1, 10, "第一章 商务文件"),
			headingNode(2, 11, "1.1 业绩概况"),
			paragraphNode(textNode("表 1-1 业绩汇总表")),
			headingNode(1, 20, "第二章 技术方案"),
			headingNode(2, 21, "2.1 架构设计"),
			paragraphNode(textNode("图 2-1 系统总体架构图")),
			headingNode(2, 22, "2.2 安全架构"),
			paragraphNode(textNode("图 2-1 安全防护拓扑图")),
			paragraphNode(textNode("表 2-1 安全等级对照表")),
			paragraphNode(textNode("表 2-1 容灾切换指标表")),
		},
	}
	renumberDocumentCaptions(&doc)
	if doc.Content[7].Content[0].Text != "图 2-2 安全防护拓扑图" {
		t.Fatalf("expected second figure renumbered to 图 2-2, got %q", doc.Content[7].Content[0].Text)
	}
	if doc.Content[9].Content[0].Text != "表 2-2 容灾切换指标表" {
		t.Fatalf("expected second table renumbered to 表 2-2, got %q", doc.Content[9].Content[0].Text)
	}
}

func TestAuditCrossChapterCommitments(t *testing.T) {
	sec1 := &docChapterSection{OutlineID: 1, Title: "第一章 商务偏离表"}
	sec1.Text.WriteString("本项目承诺总工期为 90 个自然日，提供 3 年免费质保期，故障应急响应时间不超过 2 小时。")
	sec2 := &docChapterSection{OutlineID: 2, Title: "第五章 售后服务方案"}
	sec2.Text.WriteString("项目实施周期为 120 天，免费质保期为 3 年，应急响应时间不超过 30 分钟。")

	warnings := auditCrossChapterCommitments([]*docChapterSection{sec1, sec2})
	cats := map[string]bool{}
	for _, w := range warnings {
		cats[w.Category] = true
	}
	if !cats["delivery_period"] {
		t.Fatalf("expected delivery_period mismatch warning, got %+v", warnings)
	}
	if !cats["response_time"] {
		t.Fatalf("expected response_time mismatch warning, got %+v", warnings)
	}
	if cats["warranty"] {
		t.Fatalf("did not expect warranty mismatch warning when both say 3 years, got %+v", warnings)
	}
}
