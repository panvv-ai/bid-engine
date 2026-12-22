package bidanalysisv3

import (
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
