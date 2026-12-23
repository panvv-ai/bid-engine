package docling

import "testing"

func TestDetectPagesNeedingOCRIgnoresHeaderLogosAndCatchesScansAndCertificates(t *testing.T) {
	pageSize := PageSize{Width: 595, Height: 842}
	doc := &DoclingDocument{
		Pages: map[string]PageInfo{
			"1": {Size: pageSize},
			"2": {Size: pageSize},
			"3": {Size: pageSize},
			"4": {Size: pageSize},
			"5": {Size: pageSize},
		},
		Texts: []TextItem{
			// 第 1 页：充足数字文本 + 小页眉 Logo（1.2% 面积）→ 不需要 OCR
			{Text: "第一章 招标公告：本项目面向全国公开招标采购核心设备与配套运维服务，详见招标文件各项要求。", Prov: []Provenance{{PageNo: 1}}},
			// 第 2 页：稀疏扫描页（仅 4 字）→ 需要 OCR
			{Text: "第 2 页", Prov: []Provenance{{PageNo: 2}}},
			// 第 3 页：混合页（有 60 字说明 + 一张占比 40% 的营业执照扫描图）→ 需要 OCR
			{Text: "附件二：营业执照复印件（以下为加盖公章的企业法人营业执照副本扫描图像，请评审专家核验）。", Prov: []Provenance{{PageNo: 3}}},
			// 第 4 页：数字文本 + 正常正文 → 不需要 OCR
			{Text: "第四章 评标办法：综合评分法，技术分 50 分，商务分 20 分，价格分 30 分，总计 100 分。", Prov: []Provenance{{PageNo: 4}}},
		},
		Tables: []TableItem{
			// 第 5 页：纯数字表格页（无正文 Texts，但表格字数充足）→ 不需要 OCR
			{
				Prov: []Provenance{{PageNo: 5}},
				Data: TableData{
					TableCells: []TableCell{
						{Text: "序号"}, {Text: "设备名称"}, {Text: "核心技术规格与验收指标说明"},
						{Text: "1"}, {Text: "核心交换机"}, {Text: "双主控冗余电源，支持万兆光口及高可用集群部署"},
					},
				},
			},
		},
		Pictures: []PictureItem{
			// 第 1 页小页眉 Logo：约 1.2% 面积
			{Prov: []Provenance{{PageNo: 1, BBox: BBox{L: 50, R: 250, T: 800, B: 770}}}},
			// 第 3 页营业执照大图：约 40% 面积
			{Prov: []Provenance{{PageNo: 3, BBox: BBox{L: 50, R: 500, T: 700, B: 250}}}},
		},
	}

	spans := DetectPagesNeedingOCR(doc, 5, DefaultSparsePageChars, DefaultLargePictureAreaRatio)
	if len(spans) != 1 || spans[0] != [2]int{2, 3} {
		t.Fatalf("expected OCR span [2,3], got %v", spans)
	}
}

func TestMergeOCRPagesReplacesOnlyImprovedPages(t *testing.T) {
	pageSize := PageSize{Width: 595, Height: 842}
	base := &DoclingDocument{
		Pages: map[string]PageInfo{"1": {Size: pageSize}, "2": {Size: pageSize}, "3": {Size: pageSize}},
		Texts: []TextItem{
			{SelfRef: "#/texts/0", Text: "第一页原生数字正文内容非常完整无需替换", Prov: []Provenance{{PageNo: 1}}},
			{SelfRef: "#/texts/1", Text: "第2页", Prov: []Provenance{{PageNo: 2}}},
			{SelfRef: "#/texts/2", Text: "第三页已有清晰数字正文内容超过五十个字不需要被弱OCR覆盖", Prov: []Provenance{{PageNo: 3}}},
		},
	}
	ocrDoc := &DoclingDocument{
		Pages: map[string]PageInfo{"1": {Size: pageSize}, "2": {Size: pageSize}},
		Texts: []TextItem{
			// 对应原第 2 页：OCR 识别出完整营业执照内容（远多于 3 字）→ 应替换
			{SelfRef: "#/texts/0", Text: "营业执照 统一社会信用代码 91310000123456789X 星辰科技有限公司", Prov: []Provenance{{PageNo: 1}}},
			// 对应原第 3 页：OCR 反而更少 → 不应覆盖原第 3 页
			{SelfRef: "#/texts/1", Text: "模糊内容", Prov: []Provenance{{PageNo: 2}}},
		},
	}

	changed := MergeOCRPages(base, ocrDoc, 2, 3)
	if !changed {
		t.Fatalf("expected MergeOCRPages to report changed=true")
	}
	chars := PageTextChars(base, 3)
	if chars[1] != len([]rune("第一页原生数字正文内容非常完整无需替换")) {
		t.Fatalf("page 1 unexpectedly modified: chars=%d", chars[1])
	}
	if chars[2] < 25 {
		t.Fatalf("expected page 2 to contain OCR text, got chars=%d", chars[2])
	}
	if chars[3] != len([]rune("第三页已有清晰数字正文内容超过五十个字不需要被弱OCR覆盖")) {
		t.Fatalf("page 3 should not be downgraded by weaker OCR: chars=%d", chars[3])
	}
}
