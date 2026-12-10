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
