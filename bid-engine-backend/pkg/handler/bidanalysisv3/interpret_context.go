package bidanalysisv3

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"bid-engine/pkg/db/model"
)

const (
	// interpretFullDocMaxRunes 全文较短（约 20-30 页以内）时直接传入完整原文，无需裁剪。
	interpretFullDocMaxRunes = 24000
	// interpretMaxContextRunes 单个解读批次精炼上下文的字符软上限（约 22k tokens），保证稳定落入单段，避免多段重复发送与二次 reduce。
	interpretMaxContextRunes = 30000
	// interpretNotFoundTopPages 未命中字段按关键词召回的最大候选页数。
	interpretNotFoundTopPages = 3
)

type interpretationSharedContext struct {
	FullDocument plainTextDocument
	GlobalBrief  string
	ChaptersByID map[int64]*model.BidAnalysisV3Chapter
	UnitsByPage  map[int32][]plainTextUnit
	OrderedPages []int32
}

func newInterpretationSharedContext(doc plainTextDocument, brief string, chapters []*model.BidAnalysisV3Chapter) *interpretationSharedContext {
	chMap := make(map[int64]*model.BidAnalysisV3Chapter, len(chapters))
	for _, ch := range chapters {
		if ch != nil {
			chMap[ch.ID] = ch
		}
	}
	byPage := make(map[int32][]plainTextUnit)
	pageSet := make(map[int32]bool)
	for _, u := range doc.units {
		p := u.pageStart
		if p <= 0 {
			p = 1
		}
		byPage[p] = append(byPage[p], u)
		pageSet[p] = true
	}
	ordered := make([]int32, 0, len(pageSet))
	for p := range pageSet {
		ordered = append(ordered, p)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	return &interpretationSharedContext{
		FullDocument: doc,
		GlobalBrief:  strings.TrimSpace(brief),
		ChaptersByID: chMap,
		UnitsByPage:  byPage,
		OrderedPages: ordered,
	}
}

func (s *Service) loadInterpretationSharedContext(ctx context.Context, projectID, runID int64, fields []*model.BidAnalysisV3Field, values map[int64]fieldInterpretationValues, chapters []*model.BidAnalysisV3Chapter) (*interpretationSharedContext, error) {
	doc, err := s.interpretationDocument(ctx, runID)
	if err != nil {
		return nil, err
	}
	if len(chapters) == 0 {
		_ = s.repo.DB().WithContext(ctx).Where("run_id=?", runID).Order("sort_order,id").Find(&chapters).Error
	}
	var summaryOverview string
	var summaryKeyPoints []string
	var summary model.BidAnalysisV3Summary
	if err := s.repo.DB().WithContext(ctx).Where("run_id=?", runID).First(&summary).Error; err == nil && strings.TrimSpace(summary.SummaryJSON) != "" {
		var parsed postprocessSummary
		if uErr := json.Unmarshal([]byte(summary.SummaryJSON), &parsed); uErr == nil {
			summaryOverview = strings.TrimSpace(parsed.Overview)
			summaryKeyPoints = parsed.KeyPoints
		}
	}
	brief := buildInterpretationGlobalBrief(summaryOverview, summaryKeyPoints, chapters, fields, values)
	return newInterpretationSharedContext(doc, brief, chapters), nil
}

func buildInterpretationGlobalBrief(overview string, keyPoints []string, chapters []*model.BidAnalysisV3Chapter, fields []*model.BidAnalysisV3Field, values map[int64]fieldInterpretationValues) string {
	var sb strings.Builder
	sb.WriteString("[GLOBAL_CONTEXT]\n")
	if overview != "" {
		sb.WriteString("文档整体摘要：")
		sb.WriteString(truncateRunes(overview, 800))
		sb.WriteString("\n")
	}
	if len(keyPoints) > 0 {
		sb.WriteString("核心要点：\n")
		for i, kp := range keyPoints {
			if i >= 10 {
				break
			}
			kp = strings.TrimSpace(kp)
			if kp != "" {
				sb.WriteString("- ")
				sb.WriteString(truncateRunes(kp, 180))
				sb.WriteString("\n")
			}
		}
	}
	if len(chapters) > 0 {
		sb.WriteString("章节目录结构：\n")
		for i, ch := range chapters {
			if ch == nil || i >= 24 {
				break
			}
			fmt.Fprintf(&sb, "- %s（第 %d-%d 页）\n", strings.TrimSpace(ch.ChapterTitle), ch.PageStart, ch.PageEnd)
		}
	}
	if len(fields) > 0 && len(values) > 0 {
		added := 0
		for _, f := range fields {
			if f == nil || f.ValueType == "table" || added >= 16 {
				continue
			}
			val := strings.TrimSpace(values[f.ID].Current)
			if val == "" {
				continue
			}
			if added == 0 {
				sb.WriteString("已提取核心字段概览：\n")
			}
			fmt.Fprintf(&sb, "- %s：%s\n", strings.TrimSpace(f.DisplayName), truncateRunes(val, 120))
			added++
		}
	}
	return strings.TrimSpace(sb.String())
}

// buildFieldBatchDocument 为当前字段批次构造精炼解读上下文：
// 短文档直接返回全文；长文档返回“全局摘要与目录 + 首页基础信息 + 本批字段证据页(±1) + 未命中字段关键词召回页(±1)”。
func (c *interpretationSharedContext) buildFieldBatchDocument(batch []*model.BidAnalysisV3Field, fieldPages map[int64][]int32) plainTextDocument {
	if c == nil || len([]rune(c.FullDocument.Content)) <= interpretFullDocMaxRunes {
		if c == nil {
			return plainTextDocument{}
		}
		return c.FullDocument
	}
	selected := make(map[int32]bool)
	// 始终保留前 3 页（封面/公告/投标人须知前附表起始页），覆盖基础项目上下文
	for _, p := range c.OrderedPages {
		if p <= 3 {
			selected[p] = true
		}
	}
	for _, f := range batch {
		if f == nil {
			continue
		}
		pages := fieldPages[f.ID]
		if len(pages) > 0 {
			for _, p := range pages {
				addPageWithNeighbors(selected, p)
			}
			continue
		}
		// 未提取到证据的字段，基于字段名关键词在全文快速召回最相关页（±1），兼顾漏提核验
		for _, p := range c.recallPagesByKeyword(f.DisplayName, interpretNotFoundTopPages) {
			addPageWithNeighbors(selected, p)
		}
	}
	return c.assembleSelectedPages(selected)
}

// buildClauseBatchDocument 为当前条款批次构造精炼解读上下文：
// 短文档直接返回全文；长文档返回“全局摘要与目录 + 本批条款证据页(±1)”。
func (c *interpretationSharedContext) buildClauseBatchDocument(batch []*model.BidAnalysisV3Clause, clausePages map[int64][]int32) plainTextDocument {
	if c == nil || len([]rune(c.FullDocument.Content)) <= interpretFullDocMaxRunes {
		if c == nil {
			return plainTextDocument{}
		}
		return c.FullDocument
	}
	selected := make(map[int32]bool)
	for _, cl := range batch {
		if cl == nil {
			continue
		}
		pages := clausePages[cl.ID]
		if len(pages) > 0 {
			for _, p := range pages {
				addPageWithNeighbors(selected, p)
			}
		} else if ch := c.ChaptersByID[cl.ChapterID]; ch != nil && ch.PageStart > 0 {
			addPageWithNeighbors(selected, ch.PageStart)
		}
	}
	if len(selected) == 0 {
		for _, p := range c.OrderedPages {
			if p <= 5 {
				selected[p] = true
			}
		}
	}
	return c.assembleSelectedPages(selected)
}

func addPageWithNeighbors(selected map[int32]bool, page int32) {
	if page <= 0 {
		return
	}
	if page > 1 {
		selected[page-1] = true
	}
	selected[page] = true
	selected[page+1] = true
}

func (c *interpretationSharedContext) recallPagesByKeyword(query string, topK int) []int32 {
	tokens := extractChineseSearchTokens(query)
	if len(tokens) == 0 || topK <= 0 {
		return nil
	}
	type scoredPage struct {
		page  int32
		score int
	}
	var scored []scoredPage
	for _, p := range c.OrderedPages {
		units := c.UnitsByPage[p]
		hits := 0
		for _, u := range units {
			text := strings.ToLower(u.body)
			for _, tok := range tokens {
				if strings.Contains(text, tok) {
					hits++
				}
			}
		}
		if hits > 0 {
			scored = append(scored, scoredPage{page: p, score: hits})
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].page < scored[j].page
	})
	if len(scored) > topK {
		scored = scored[:topK]
	}
	out := make([]int32, 0, len(scored))
	for _, item := range scored {
		out = append(out, item.page)
	}
	return out
}

func extractChineseSearchTokens(raw string) []string {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	if cleaned == "" {
		return nil
	}
	parts := strings.FieldsFunc(cleaned, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	})
	seen := make(map[string]bool)
	out := make([]string, 0, len(parts)+2)
	add := func(tok string) {
		if len([]rune(tok)) < 2 || seen[tok] {
			return
		}
		seen[tok] = true
		out = append(out, tok)
	}
	for _, part := range parts {
		add(part)
		runes := []rune(part)
		// 对较长中文词组提取前 4 字与后 4 字核心词，提高召回率（如“投标保证金缴纳方式”→“投标保证”、“保证金”）
		if len(runes) >= 5 {
			add(string(runes[:4]))
			add(string(runes[len(runes)-4:]))
		}
	}
	return out
}

func (c *interpretationSharedContext) assembleSelectedPages(selected map[int32]bool) plainTextDocument {
	units := make([]plainTextUnit, 0, len(selected)*4+1)
	totalRunes := 0
	if c.GlobalBrief != "" {
		units = append(units, plainTextUnit{
			pageStart: 0, pageEnd: 0, kind: "summary",
			marker: "[GLOBAL_SUMMARY]", body: c.GlobalBrief,
		})
		totalRunes += len([]rune(c.GlobalBrief))
	}
	for _, p := range c.OrderedPages {
		if !selected[p] {
			continue
		}
		for _, u := range c.UnitsByPage[p] {
			uRunes := len([]rune(u.body))
			if totalRunes+uRunes > interpretMaxContextRunes && len(units) > 1 {
				break
			}
			units = append(units, u)
			totalRunes += uRunes
		}
		if totalRunes >= interpretMaxContextRunes {
			break
		}
	}
	if len(units) == 0 {
		return c.FullDocument
	}
	doc := plainTextDocument{units: units}
	var sb strings.Builder
	for _, u := range units {
		sb.WriteString(u.marker)
		sb.WriteByte('\n')
		sb.WriteString(u.body)
		sb.WriteString("\n\n")
		if u.block != nil {
			doc.Packet.Blocks = append(doc.Packet.Blocks, *u.block)
		}
		if u.table != nil {
			doc.Packet.Tables = append(doc.Packet.Tables, *u.table)
		}
		if u.pageStart > 0 && (doc.Packet.PageStart == 0 || u.pageStart < doc.Packet.PageStart) {
			doc.Packet.PageStart = u.pageStart
		}
		if u.pageEnd > doc.Packet.PageEnd {
			doc.Packet.PageEnd = u.pageEnd
		}
	}
	doc.Content = strings.TrimSpace(sb.String())
	if doc.Content == "" {
		return c.FullDocument
	}
	return doc
}
