package bidanalysisv3

import (
	"fmt"
	"strings"
	"testing"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/repo/docling"
)

func TestDocumentTextCharsCountsTablesAndCaptions(t *testing.T) {
	doc := &docling.DoclingDocument{
		Pages: map[string]docling.PageInfo{
			"1": {Size: docling.PageSize{Width: 595, Height: 842}},
			"2": {Size: docling.PageSize{Width: 595, Height: 842}},
		},
		Texts: []docling.TextItem{
			{Text: "第 1 页", Prov: []docling.Provenance{{PageNo: 1}}},
		},
		Tables: []docling.TableItem{
			{
				Captions: []docling.TextItem{{Text: "评分标准表"}},
				Prov:     []docling.Provenance{{PageNo: 1}, {PageNo: 2}},
				Data: docling.TableData{
					TableCells: []docling.TableCell{
						{Text: "评审因素"},
						{Text: "分值"},
						{Text: "技术方案响应度与实施保障措施"},
						{Text: "40分"},
					},
				},
			},
			{
				Prov: []docling.Provenance{{PageNo: 2}},
				Data: docling.TableData{
					Grid: [][]docling.TableCell{
						{{Text: "设备名称"}, {Text: "核心交换机"}},
					},
				},
			},
		},
	}

	got := documentTextChars(doc)
	// "第 1 页"(5) + "评分标准表"(5) + "评审因素"(4) + "分值"(2) + "技术方案响应度与实施保障措施"(14) + "40分"(3) + "设备名称"(4) + "核心交换机"(5) = 42
	if got != 42 {
		t.Fatalf("documentTextChars = %d, want 42", got)
	}

	chunk := &model.BidAnalysisV3DocumentChunk{ID: 1, ChunkNo: 1, PageStart: 1, PageEnd: 2}
	idx := buildChunkIndex(1, 1, chunk, doc, false)
	if idx.Chunk.TextChars != 42 {
		t.Fatalf("chunk.TextChars = %d, want 42", idx.Chunk.TextChars)
	}
	if len(idx.Pages) != 2 {
		t.Fatalf("len(Pages) = %d, want 2", len(idx.Pages))
	}
	sumPages := int(idx.Pages[0].TextChars + idx.Pages[1].TextChars)
	if sumPages != 42 {
		t.Fatalf("sum(page.TextChars) = %d, want 42", sumPages)
	}
	if idx.Pages[0].TextChars == 0 || idx.Pages[1].TextChars == 0 {
		t.Fatalf("expected both table pages to have non-zero TextChars, got %d and %d", idx.Pages[0].TextChars, idx.Pages[1].TextChars)
	}
}

func TestInsightTraceProgressStepMonotonic(t *testing.T) {
	var verifyDone int32
	steps := []struct {
		node, status string
		want         int32
	}{
		{"rule_checks", "running", 1},
		{"rule_checks", "done", 2},
		{"curate_risks", "running", 3},
		{"curate_risks", "done", 4},
		{"verify_item", "done", 5},
		{"verify_item", "done", 5},
		{"verify_item", "done", 6},
		{"verify_item", "done", 6},
		{"verify_item", "done", 7},
		{"prioritize", "done", 8},
		{"critic", "done", 9},
	}
	for _, tc := range steps {
		got := insightTraceProgressStep(tc.node, tc.status, &verifyDone)
		if got != tc.want {
			t.Fatalf("insightTraceProgressStep(%s, %s) = %d, want %d", tc.node, tc.status, got, tc.want)
		}
	}
}

func TestRefinedInterpretationContextCompressesLongDocAndPreservesEvidence(t *testing.T) {
	// 构造一份 60 页、超 24,000 字的长文档
	units := make([]plainTextUnit, 0, 60)
	var full strings.Builder
	filler := strings.Repeat("常规技术条款与通用合同示范文本说明内容。", 25)
	for p := int32(1); p <= 60; p++ {
		body := filler
		if p == 18 {
			body = "投标保证金金额为人民币50万元，须通过基本户转账。"
		}
		if p == 42 {
			body = "本项目的免费质保期要求不少于36个月，自最终验收合格之日起计算。"
		}
		marker := fmt.Sprintf("[BLOCK block_ref=b%d page=%d]", p, p)
		units = append(units, plainTextUnit{pageStart: p, pageEnd: p, kind: "block", marker: marker, body: body})
		full.WriteString(marker)
		full.WriteByte('\n')
		full.WriteString(body)
		full.WriteString("\n\n")
	}
	doc := plainTextDocument{Content: full.String(), units: units}
	chapters := []*model.BidAnalysisV3Chapter{{ID: 1, ChapterTitle: "第一章 招标公告", PageStart: 1, PageEnd: 10}}
	brief := buildInterpretationGlobalBrief("本项目采购核心设备。", []string{"质保期36个月"}, chapters, nil, nil)
	shared := newInterpretationSharedContext(doc, brief, chapters)

	fields := []*model.BidAnalysisV3Field{
		{ID: 1, FieldKey: "bid_security", DisplayName: "投标保证金", ExtractStatus: "found"},
		{ID: 2, FieldKey: "warranty_period", DisplayName: "质保期", ExtractStatus: "not_found"},
	}
	fieldPages := map[int64][]int32{1: {18}}
	refined := shared.buildFieldBatchDocument(fields, fieldPages)

	if len([]rune(refined.Content)) >= len([]rune(doc.Content))/2 {
		t.Fatalf("expected refined context to shrink substantially: refined=%d full=%d", len([]rune(refined.Content)), len([]rune(doc.Content)))
	}
	if !strings.Contains(refined.Content, "[GLOBAL_SUMMARY]") {
		t.Fatalf("expected global summary in refined context")
	}
	if !strings.Contains(refined.Content, "人民币50万元") {
		t.Fatalf("expected evidence page 18 content in refined context")
	}
	if !strings.Contains(refined.Content, "免费质保期要求不少于36个月") {
		t.Fatalf("expected keyword-recalled page 42 for not_found field in refined context")
	}
}
