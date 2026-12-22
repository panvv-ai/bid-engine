package bidreview

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"bid-engine/pkg/repo/docling"
)

func doclingDocFromJSON(t *testing.T, raw string) *docling.DoclingDocument {
	t.Helper()
	var doc docling.DoclingDocument
	require.NoError(t, json.Unmarshal([]byte(raw), &doc))
	return &doc
}

func TestBuildParsedPagesKeepsEveryPageIncludingBlank(t *testing.T) {
	doc := doclingDocFromJSON(t, `{
		"pages": {"1": {"size": {"width": 595, "height": 842}}, "2": {"size": {"width": 595, "height": 842}}, "3": {"size": {"width": 595, "height": 842}}},
		"texts": [
			{"text": "第一章 投标函", "label": "section_header", "content_layer": "body", "prov": [{"page_no": 1, "bbox": {"l": 10, "t": 800, "r": 200, "b": 780}}]},
			{"text": "我方承诺按招标文件要求履约。", "label": "text", "content_layer": "body", "prov": [{"page_no": 1, "bbox": {"l": 10, "t": 760, "r": 500, "b": 740}}]},
			{"text": "某某公司", "label": "page_header", "content_layer": "furniture", "prov": [{"page_no": 3, "bbox": {"l": 10, "t": 830, "r": 100, "b": 820}}]}
		],
		"tables": [
			{"label": "table", "prov": [{"page_no": 3, "bbox": {"l": 10, "t": 700, "r": 500, "b": 500}}],
			 "data": {"num_rows": 2, "num_cols": 2, "grid": [[{"text": "品名"}, {"text": "数量"}], [{"text": "服务器"}, {"text": "4"}]]}}
		]
	}`)
	parsed := buildParsedPages(doc, 3)
	require.Len(t, parsed.Pages, 3)
	require.Equal(t, []int{1, 2, 3}, []int{parsed.Pages[0].PageNo, parsed.Pages[1].PageNo, parsed.Pages[2].PageNo})
	require.Equal(t, "第一章 投标函\n我方承诺按招标文件要求履约。", parsed.Pages[0].Content)
	require.Equal(t, "", parsed.Pages[1].Content, "空白页必须保留，供版式扫描识别")
	require.Equal(t, 595.0, parsed.Pages[1].Width)
	require.Equal(t, "品名 | 数量\n服务器 | 4", parsed.Pages[2].Content)
	types := map[string]int{}
	for _, b := range parsed.Pages[2].Blocks {
		types[b.Type]++
	}
	require.Equal(t, 1, types["table"])
	require.Equal(t, 1, types["furniture"])
}

func TestSparsePageSpansMergesContiguousPages(t *testing.T) {
	long := "这是一段足够长的投标文件正文内容，用于模拟具有完整文本层的页面，字数明显超过稀疏阈值。"
	doc := &parsedDoc{Pages: []parsedPage{
		{PageNo: 1, Content: long},
		{PageNo: 2, Content: ""},
		{PageNo: 3, Content: "营业执照"},
		{PageNo: 4, Content: long},
		{PageNo: 5, Content: ""},
	}}
	require.Equal(t, [][2]int{{2, 3}, {5, 5}}, sparsePageSpans(doc, reviewSparsePageChars))
	require.Empty(t, sparsePageSpans(&parsedDoc{Pages: []parsedPage{{PageNo: 1, Content: long}}}, reviewSparsePageChars))
}

func TestShiftParsedPagesMovesPagesAndBlocks(t *testing.T) {
	doc := &parsedDoc{Pages: []parsedPage{{PageNo: 1, Blocks: []parsedBlock{{PageNo: 1}}}, {PageNo: 2}}}
	shiftParsedPages(doc, 11)
	require.Equal(t, 11, doc.Pages[0].PageNo)
	require.Equal(t, 11, doc.Pages[0].Blocks[0].PageNo)
	require.Equal(t, 12, doc.Pages[1].PageNo)
}

func TestDoclingCoversEveryPage(t *testing.T) {
	full := doclingDocFromJSON(t, `{"pages": {"1": {}, "2": {}}}`)
	require.True(t, doclingCoversEveryPage(full, 2))
	require.False(t, doclingCoversEveryPage(full, 3))
	gap := doclingDocFromJSON(t, `{"pages": {"1": {}, "3": {}}}`)
	require.False(t, doclingCoversEveryPage(gap, 2))
	require.False(t, doclingCoversEveryPage(nil, 1))
}

func TestIsTransientDoclingError(t *testing.T) {
	require.True(t, isTransientDoclingError(errString("docling api status=503: busy")))
	require.True(t, isTransientDoclingError(errString("docling processing timed out (status=504)")))
	require.False(t, isTransientDoclingError(errString("Docling 页数不完整：期望 5 页，实际 4 页")))
	require.False(t, isTransientDoclingError(nil))
}

func TestBuildTenderPacketsHalvingSplitsPacket(t *testing.T) {
	pages := make([]parsedPage, 0, 6)
	for i := 1; i <= 6; i++ {
		content := ""
		for len([]rune(content)) < 2000 {
			content += "招标文件第" + string(rune('0'+i)) + "页正文内容。"
		}
		pages = append(pages, parsedPage{PageNo: i, Content: content})
	}
	full := buildTenderPackets(1, pages, tenderPacketChars)
	require.Len(t, full, 1)
	halves := buildTenderPackets(1, full[0].Pages, tenderPacketChars/2)
	require.GreaterOrEqual(t, len(halves), 2)
	covered := map[int]bool{}
	for _, packet := range halves {
		for _, page := range packet.Pages {
			covered[page.PageNo] = true
		}
	}
	require.Len(t, covered, 6, "拆包后必须覆盖原包全部页面")
}

type errString string

func (e errString) Error() string { return string(e) }
