package bidreview

import (
	"strings"

	"bid-engine/pkg/db/model"
	bidreviewRepo "bid-engine/pkg/repo/bidreview"
)

// ================================================================
// 解析结果数据结构与落库载荷（解析流程见 doc_parse.go）
// ================================================================

type parsedBlock struct {
	PageNo    int
	Type      string
	Content   string
	TableJSON string
	Left      float64
	Top       float64
	Width     float64
	Height    float64
	SortOrder int32
}

// StructuredTablePayload 持久化在 bid_review_v2_document_block.table_json 中的结构化表格网格。
type StructuredTablePayload struct {
	PageNo  int        `json:"page_no"`
	Headers []string   `json:"headers"`
	Rows    [][]string `json:"rows"`
}

type parsedPage struct {
	PageNo  int
	Content string
	Width   float64
	Height  float64
	Blocks  []parsedBlock
}

type parsedDoc struct {
	Pages []parsedPage
}

// ================================================================
// 分块与术语倒排
// ================================================================

// buildDocumentPayload 把解析结果转成落库载荷（页 / 块 / 分块 / 术语索引）
func buildDocumentPayload(projectID, fileID int64, doc *parsedDoc, chunkChars, overlap int) *bidreviewRepo.DocumentPayload {
	if chunkChars <= 0 {
		chunkChars = 1800
	}
	if overlap < 0 {
		overlap = 0
	}
	if overlap >= chunkChars {
		overlap = chunkChars / 5
	}
	payload := &bidreviewRepo.DocumentPayload{
		Pages:  make([]*model.BidReviewV2DocumentPage, 0, len(doc.Pages)),
		Blocks: make([]*model.BidReviewV2DocumentBlock, 0),
		Chunks: make([]*model.BidReviewV2DocumentChunk, 0),
		Terms:  make([]*bidreviewRepo.TermSeed, 0),
	}
	for _, p := range doc.Pages {
		payload.Pages = append(payload.Pages, &model.BidReviewV2DocumentPage{
			ProjectID: projectID, FileID: fileID, PageNo: int32(p.PageNo),
			Content: p.Content, CharCount: int32(len([]rune(p.Content))), Width: p.Width, Height: p.Height,
		})
		for _, b := range p.Blocks {
			payload.Blocks = append(payload.Blocks, &model.BidReviewV2DocumentBlock{
				ProjectID: projectID, FileID: fileID, PageNo: int32(b.PageNo), BlockType: b.Type,
				Content: b.Content, TableJSON: b.TableJSON, BBoxLeft: b.Left, BBoxTop: b.Top, BBoxWidth: b.Width, BBoxHeight: b.Height,
				SortOrder: b.SortOrder,
			})
		}
	}

	// 按页顺序拼接分块（保持页码区间，便于回原文定位）
	type pageUnit struct {
		pageNo  int
		content string
	}
	units := make([]pageUnit, 0, len(doc.Pages))
	for _, p := range doc.Pages {
		if strings.TrimSpace(p.Content) == "" {
			continue
		}
		units = append(units, pageUnit{pageNo: p.PageNo, content: p.Content})
	}

	// 仅保留分页分块，不再构建旧 MySQL 2/3-gram 倒排索引（取证召回已统一交由 bid-agent pgvector 混合检索）
	chunkNo := int32(0)
	var buf strings.Builder
	startPage, endPage := 0, 0
	flush := func() {
		content := strings.TrimSpace(buf.String())
		if content == "" {
			return
		}
		chunkNo++
		payload.Chunks = append(payload.Chunks, &model.BidReviewV2DocumentChunk{
			ProjectID: projectID, FileID: fileID, ChunkNo: chunkNo,
			PageStart: int32(startPage), PageEnd: int32(endPage),
			Content: content, CharCount: int32(len([]rune(content))),
		})
		// 保留尾部重叠，避免跨块切断语义
		tail := tailRunes(content, overlap)
		buf.Reset()
		if tail != "" {
			buf.WriteString(tail)
		}
	}

	for _, u := range units {
		if endPage == 0 {
			startPage = u.pageNo
		}
		endPage = u.pageNo
		if buf.Len() > 0 {
			buf.WriteString("\n")
		}
		buf.WriteString(u.content)
		if len([]rune(buf.String())) >= chunkChars {
			flush()
			startPage = endPage
		}
	}
	flush()
	return payload
}

func tailRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= n {
		return ""
	}
	return string(runes[len(runes)-n:])
}

// ================================================================
// 目录页启发式识别（供 bid-agent get_bid_toc 工具快速定位章节）
// ================================================================

// isTOCPage 判断投标文件页面是否为目录页：
// 1. 页码通常位于前 15 页；
// 2. 包含“目录”标题或连续点线引导符/密集页码行。
func isTOCPage(pageNo int, content string) bool {
	if pageNo <= 0 || pageNo > 15 {
		return false
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	compact := strings.ReplaceAll(strings.ReplaceAll(trimmed, " ", ""), "\u3000", "")
	if strings.Contains(compact, "目录") || strings.Contains(strings.ToUpper(compact), "CONTENTS") {
		return true
	}
	dottedLines := 0
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "....") || strings.Contains(line, "……") {
			dottedLines++
		}
	}
	return dottedLines >= 4
}
