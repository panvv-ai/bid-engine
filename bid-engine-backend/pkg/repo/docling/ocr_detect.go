package docling

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// DefaultSparsePageChars 单页正文+表格低于该字数时视为扫描/空白页，触发定向 OCR。
	DefaultSparsePageChars = 40
	// DefaultLargePictureAreaRatio 单页中任意图片占位面积达到页面面积该比例时触发定向 OCR，
	// 过滤掉约 1%–3% 的页眉/页脚 Logo，精准捕获公章、营业执照、资质证书与插图表格。
	DefaultLargePictureAreaRatio = 0.18
)

// TableTextChars 统计单个表格（表题 + 单元格）的非空白字符数，优先使用 TableCells 避免合并单元格重复计数。
func TableTextChars(tbl TableItem) int {
	total := 0
	for _, c := range tbl.Captions {
		total += len([]rune(strings.TrimSpace(c.Text)))
	}
	if len(tbl.Data.TableCells) > 0 {
		for _, cell := range tbl.Data.TableCells {
			total += len([]rune(strings.TrimSpace(cell.Text)))
		}
		return total
	}
	for _, row := range tbl.Data.Grid {
		for _, cell := range row {
			total += len([]rune(strings.TrimSpace(cell.Text)))
		}
	}
	return total
}

// PageTextChars 统计 DoclingDocument 各页（1..expectedPages）的文本与表格总字数。
func PageTextChars(doc *DoclingDocument, expectedPages int) map[int]int {
	chars := make(map[int]int, expectedPages)
	if doc == nil {
		return chars
	}
	for _, t := range doc.Texts {
		n := len([]rune(strings.TrimSpace(t.Text)))
		if n == 0 {
			continue
		}
		seen := make(map[int]struct{}, len(t.Prov))
		for _, p := range t.Prov {
			if _, dup := seen[p.PageNo]; dup {
				continue
			}
			seen[p.PageNo] = struct{}{}
			chars[p.PageNo] += n
		}
	}
	for _, tbl := range doc.Tables {
		n := TableTextChars(tbl)
		if n == 0 || len(tbl.Prov) == 0 {
			continue
		}
		seen := make(map[int]struct{}, len(tbl.Prov))
		pages := make([]int, 0, len(tbl.Prov))
		for _, p := range tbl.Prov {
			if _, dup := seen[p.PageNo]; dup {
				continue
			}
			seen[p.PageNo] = struct{}{}
			pages = append(pages, p.PageNo)
		}
		perPage := n / len(pages)
		rem := n % len(pages)
		for idx, pageNo := range pages {
			add := perPage
			if idx < rem {
				add++
			}
			chars[pageNo] += add
		}
	}
	return chars
}

// PageMaxPictureAreaRatio 计算每页最大图片区域占整页面积的比例（0..1）。
func PageMaxPictureAreaRatio(doc *DoclingDocument) map[int]float64 {
	ratios := make(map[int]float64)
	if doc == nil {
		return ratios
	}
	for _, pic := range doc.Pictures {
		for _, prov := range pic.Prov {
			info, ok := doc.Pages[strconv.Itoa(prov.PageNo)]
			if !ok || info.Size.Width <= 0 || info.Size.Height <= 0 {
				continue
			}
			pageArea := info.Size.Width * info.Size.Height
			w := math.Abs(prov.BBox.R - prov.BBox.L)
			h := math.Abs(prov.BBox.T - prov.BBox.B)
			if w <= 0 || h <= 0 {
				continue
			}
			ratio := (w * h) / pageArea
			if ratio > 1 {
				ratio = 1
			}
			if ratio > ratios[prov.PageNo] {
				ratios[prov.PageNo] = ratio
			}
		}
	}
	return ratios
}

// DetectPagesNeedingOCR 识别需要定向中英文 OCR 的连续页码区间 [start, end]（1 起始）：
// 满足以下任一条件的页面均会触发：
//  1. 文本层 + 表格字数 < minTextChars（扫描页/纯图片页）
//  2. 页内存在占比 >= minPictureAreaRatio 的大面积嵌图（证照/公章/图表扫描插图）
func DetectPagesNeedingOCR(doc *DoclingDocument, expectedPages, minTextChars int, minPictureAreaRatio float64) [][2]int {
	if doc == nil || expectedPages <= 0 {
		return nil
	}
	if minTextChars <= 0 {
		minTextChars = DefaultSparsePageChars
	}
	chars := PageTextChars(doc, expectedPages)
	picRatios := PageMaxPictureAreaRatio(doc)

	var spans [][2]int
	for p := 1; p <= expectedPages; p++ {
		need := chars[p] < minTextChars || (minPictureAreaRatio > 0 && picRatios[p] >= minPictureAreaRatio)
		if !need {
			continue
		}
		if len(spans) > 0 && spans[len(spans)-1][1] == p-1 {
			spans[len(spans)-1][1] = p
		} else {
			spans = append(spans, [2]int{p, p})
		}
	}
	return spans
}

// MergeOCRPages 将子区间 [spanStart, spanEnd] 的定向 OCR 解析结果合并回原页块 DoclingDocument：
// 逐页对比字符数，仅当 OCR 产出更多字符时替换该页的 Texts 与 Tables，数字层本身更完整的页面保持原样。
func MergeOCRPages(base, ocrDoc *DoclingDocument, spanStart, spanEnd int) bool {
	if base == nil || ocrDoc == nil || spanStart <= 0 || spanEnd < spanStart {
		return false
	}
	spanLen := spanEnd - spanStart + 1
	baseChars := PageTextChars(base, len(base.Pages))
	ocrLocalChars := PageTextChars(ocrDoc, spanLen)

	replacePages := make(map[int]bool, spanLen)
	for localPage := 1; localPage <= spanLen; localPage++ {
		targetPage := spanStart + localPage - 1
		if ocrLocalChars[localPage] > baseChars[targetPage] {
			replacePages[targetPage] = true
		}
	}
	if len(replacePages) == 0 {
		return false
	}

	// 过滤掉原文档中被替换页的 Texts，保留其它页不变
	filteredTexts := make([]TextItem, 0, len(base.Texts)+len(ocrDoc.Texts))
	for _, item := range base.Texts {
		if len(item.Prov) > 0 && replacePages[item.Prov[0].PageNo] {
			continue
		}
		filteredTexts = append(filteredTexts, item)
	}
	// 追加 OCR 文档中胜出页的 Texts（页码平移至块内坐标，self_ref 加前缀避免与原块冲突）
	for i, item := range ocrDoc.Texts {
		if len(item.Prov) == 0 {
			continue
		}
		targetPage := spanStart + item.Prov[0].PageNo - 1
		if !replacePages[targetPage] {
			continue
		}
		cp := item
		cp.Prov = make([]Provenance, len(item.Prov))
		for pi, pr := range item.Prov {
			pr.PageNo = spanStart + pr.PageNo - 1
			cp.Prov[pi] = pr
		}
		cp.SelfRef = fmt.Sprintf("#/ocr_%d_%d/texts/%d", spanStart, spanEnd, i)
		filteredTexts = append(filteredTexts, cp)
	}
	base.Texts = filteredTexts

	// 同样按页替换 Tables
	filteredTables := make([]TableItem, 0, len(base.Tables)+len(ocrDoc.Tables))
	for _, tbl := range base.Tables {
		if len(tbl.Prov) > 0 && replacePages[tbl.Prov[0].PageNo] {
			continue
		}
		filteredTables = append(filteredTables, tbl)
	}
	for i, tbl := range ocrDoc.Tables {
		if len(tbl.Prov) == 0 {
			continue
		}
		targetPage := spanStart + tbl.Prov[0].PageNo - 1
		if !replacePages[targetPage] {
			continue
		}
		cp := tbl
		cp.Prov = make([]Provenance, len(tbl.Prov))
		for pi, pr := range tbl.Prov {
			pr.PageNo = spanStart + pr.PageNo - 1
			cp.Prov[pi] = pr
		}
		cp.SelfRef = fmt.Sprintf("#/ocr_%d_%d/tables/%d", spanStart, spanEnd, i)
		filteredTables = append(filteredTables, cp)
	}
	base.Tables = filteredTables
	return true
}
