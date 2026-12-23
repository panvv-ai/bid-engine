package bidreview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/repo/converter"
	"bid-engine/pkg/repo/docling"
	"bid-engine/pkg/utils"
)

// ================================================================
// 审核文件统一解析管线（招标文件与投标文件共用）
//
//  1. 准备 PDF：PDF 原件直接使用；DOC/DOCX 经文档转换服务转 PDF（已转换过的复用对象存储中的 PDF），
//     保证预览页码与解析页码一致。
//  2. 切分页块：每块 5 页（与招标解析 V3 保持一致，最大化跨模块 Docling 缓存命中率并提升进度刷新频率与负载均衡），
//     单块超过 1MB 时继续二分。
//  3. 页块并发解析：共享审核侧 Docling 槽位；每次请求校验“每一页都被处理”，瞬时故障退避重试。
//  4. 逐页组装：PDF 的每一页都保留（空白页/纯图片页同样落库，供版式扫描与覆盖率统计如实识别）。
//  5. 稀疏页定向 OCR：逐页统计文本层字数（正文 + 表格），不足阈值的页面（扫描件、图片页）单独以中英文
//     OCR 重新识别，结果更完整时替换该页；不会因为同一页块里其它页文字多而漏掉扫描页。
// ================================================================

const (
	reviewChunkPages     = 5
	reviewChunkMaxBytes  = int64(1 << 20)
	reviewMaxSourcePages = 1000
	// reviewSparsePageChars 单页文本层（正文 + 表格）低于该字数视为扫描件/图片页，触发定向 OCR。
	reviewSparsePageChars = 40
	reviewDoclingAttempts = 3
	reviewDocTimeoutSec   = 600
)

// reviewDoclingBackoff Docling 瞬时故障（超时/连接/5xx）重试前的等待时长。
var reviewDoclingBackoff = []time.Duration{3 * time.Second, 15 * time.Second}

// reviewDoclingSlots 同一后端进程中，审核模块最多两个 Docling 请求并发（招标、投标、多项目共享）。
var reviewDoclingSlots = make(chan struct{}, 2)

func reviewDoclingOptions(cacheKey string) *docling.ParseOptions {
	// 首轮关闭整块 OCR，直接读取 PDF 数字文本层与精准表格（实测数字 PDF 提速约 25%+ 且文本/表格逐字节一致）；
	// 随后由 DetectPagesNeedingOCR 对稀疏扫描页与大面积嵌图页（证照/公章等）执行定向中英文 OCR。
	doOCR := false
	return &docling.ParseOptions{ToFormats: []string{"json"}, TableMode: "accurate", DoOCR: &doOCR, DocumentTimeout: reviewDocTimeoutSec, CacheKey: cacheKey}
}

func reviewDoclingOCROptions(cacheKey string) *docling.ParseOptions {
	ocr := true
	return &docling.ParseOptions{ToFormats: []string{"json"}, TableMode: "accurate", DoOCR: &ocr, OCRLang: []string{"zh", "en"}, DocumentTimeout: reviewDocTimeoutSec, CacheKey: cacheKey}
}

func reviewFileSHA256(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func reviewChunkCacheKey(pdfSHA string, pageStart, pageEnd int) string {
	if strings.TrimSpace(pdfSHA) == "" {
		return ""
	}
	return fmt.Sprintf("pdf:%s:pages:%d-%d", pdfSHA, pageStart, pageEnd)
}

// ── 1. 准备 PDF ────────────────────────────────────────────────

// preparedReviewPDF 本地可解析的 PDF 及其来源信息。
type preparedReviewPDF struct {
	LocalPath string
	PageCount int
	// PDFSHA256 规范化 PDF 内容摘要，用于跨模块（招标解析/标书审核）命中 Docling 内容缓存。
	PDFSHA256 string
	// Converted 为 true 表示本地 PDF 由 DOC/DOCX 转换得到（或复用了此前转换结果）。
	Converted bool
	// ReusedObject 非空表示直接复用了对象存储中已有的转换结果，无需重复上传。
	ReusedObject string
}

// prepareReviewPDF 下载源文件并得到本地 PDF。DOC/DOCX 优先复用文件记录中已转换的 PDF 对象，
// 不存在或读取失败时调用文档转换服务重新转换。
func (s *svcImpl) prepareReviewPDF(ctx context.Context, workDir string, f *model.BidReviewV2File) (*preparedReviewPDF, error) {
	if strings.TrimSpace(f.FileObject) == "" {
		return nil, asNonRetryable(fmt.Errorf("文件 %s 缺少存储对象", f.FileName))
	}
	ext := strings.ToLower(filepath.Ext(f.FileName))
	if ext != ".pdf" && ext != ".doc" && ext != ".docx" {
		return nil, asNonRetryable(fmt.Errorf("文件 %s 格式不受支持，仅支持 PDF、DOC、DOCX", f.FileName))
	}
	out := &preparedReviewPDF{}
	if ext == ".pdf" {
		out.LocalPath = filepath.Join(workDir, fmt.Sprintf("source-%d.pdf", f.ID))
		if err := s.oss.Get(ctx, f.FileObject, out.LocalPath); err != nil {
			return nil, fmt.Errorf("下载文件 %s 失败: %w", f.FileName, err)
		}
	} else {
		out.Converted = true
		cached := strings.TrimSpace(f.PdfObject)
		if cached != "" && cached != f.FileObject {
			local := filepath.Join(workDir, fmt.Sprintf("converted-%d.pdf", f.ID))
			if err := s.oss.Get(ctx, cached, local); err == nil {
				if _, countErr := utils.PageCount(local); countErr == nil {
					out.LocalPath, out.ReusedObject = local, cached
				}
			}
		}
		if out.LocalPath == "" {
			src := filepath.Join(workDir, fmt.Sprintf("source-%d%s", f.ID, ext))
			if err := s.oss.Get(ctx, f.FileObject, src); err != nil {
				return nil, fmt.Errorf("下载文件 %s 失败: %w", f.FileName, err)
			}
			converted, err := converter.GetInstance().ConvertToPDF(ctx, src)
			if err != nil {
				return nil, fmt.Errorf("转换文件 %s 为 PDF 失败: %w", f.FileName, err)
			}
			out.LocalPath = filepath.Join(workDir, fmt.Sprintf("converted-%d.pdf", f.ID))
			if err := moveFile(converted, out.LocalPath); err != nil {
				return nil, fmt.Errorf("保存转换后的 PDF 失败: %w", err)
			}
		}
	}
	pageCount, err := utils.PageCount(out.LocalPath)
	if err != nil {
		return nil, fmt.Errorf("读取文件 %s 页数失败: %w", f.FileName, err)
	}
	if pageCount > reviewMaxSourcePages {
		return nil, asNonRetryable(fmt.Errorf("文件 %s 共 %d 页，超过 %d 页限制", f.FileName, pageCount, reviewMaxSourcePages))
	}
	out.PageCount = pageCount
	out.PDFSHA256 = reviewFileSHA256(out.LocalPath)
	return out, nil
}

// ── 文件级入口 ──────────────────────────────────────────────────

// parseReviewFile 完整处理一个审核文件：准备 PDF → 写入预览 PDF 对象 → 统一解析。
// pdfObjectKey 为转换结果在对象存储中的固定位置；useSourceAsPDF=true 时 PDF 原件直接作为预览 PDF（不重复上传）。
// 成功时写入 pdf_object / pdf_url / page_count（PDF 真实页数），失败时把文件标记为 failed；
// parse_status=parsed 由调用方在后续入库/提取全部完成后写入。
func (s *svcImpl) parseReviewFile(ctx context.Context, workDir string, f *model.BidReviewV2File, pdfObjectKey string, useSourceAsPDF bool, progress func(done, total int)) (*parsedDoc, error) {
	fail := func(err error) (*parsedDoc, error) {
		if ctx.Err() == nil {
			_ = s.repo.UpdateFile(ctx, f.ID, map[string]interface{}{"parse_status": "failed", "parse_error": err.Error()})
		}
		return nil, err
	}
	prepared, err := s.prepareReviewPDF(ctx, workDir, f)
	if err != nil {
		return fail(err)
	}
	pdfObject, pdfURL := pdfObjectKey, pdfObjectKey
	switch {
	case !prepared.Converted && useSourceAsPDF:
		pdfObject, pdfURL = f.FileObject, firstNonEmpty(f.FileURL, f.FileObject)
	case prepared.ReusedObject != "":
		pdfObject, pdfURL = prepared.ReusedObject, firstNonEmpty(f.PdfURL, prepared.ReusedObject)
	default:
		if err := s.oss.Put(ctx, pdfObjectKey, prepared.LocalPath); err != nil {
			return fail(fmt.Errorf("保存文件 %s 的 PDF 失败: %w", f.FileName, err))
		}
	}
	if err := s.repo.UpdateFile(ctx, f.ID, map[string]interface{}{
		"pdf_object": pdfObject, "pdf_url": pdfURL, "page_count": prepared.PageCount,
	}); err != nil {
		return nil, err
	}
	doc, err := s.parseReviewPDF(ctx, f.FileName, prepared.LocalPath, prepared.PageCount, prepared.PDFSHA256, progress)
	if err != nil {
		return fail(err)
	}
	return doc, nil
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return err
	}
	return os.Remove(src)
}

// ── 2/3. 页块并发解析 ──────────────────────────────────────────

// parseReviewPDF 将本地 PDF 切分为页块并发解析，返回包含 PDF 每一页的逐页结果。
// progress 回调参数为已完成页块数与页块总数。
func (s *svcImpl) parseReviewPDF(ctx context.Context, fileName, pdfPath string, pageCount int, pdfSHA string, progress func(done, total int)) (*parsedDoc, error) {
	chunks, err := utils.SplitPDFByRangesContext(ctx, pdfPath, reviewChunkPages, reviewChunkMaxBytes)
	if err != nil {
		return nil, fmt.Errorf("切分文件 %s 失败: %w", fileName, err)
	}
	if len(chunks) == 0 {
		return nil, asNonRetryable(fmt.Errorf("文件 %s 没有可解析的页面", fileName))
	}
	results := make([]*parsedDoc, len(chunks))
	chunkCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		firstErr error
		done     int
	)
	for i, chunk := range chunks {
		i, chunk := i, chunk
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case reviewDoclingSlots <- struct{}{}:
				defer func() { <-reviewDoclingSlots }()
			case <-chunkCtx.Done():
				return
			}
			doc, parseErr := s.parseReviewChunk(chunkCtx, chunk.Path, chunk.PageStart, chunk.PageEnd-chunk.PageStart+1, pdfSHA)
			mu.Lock()
			defer mu.Unlock()
			if parseErr != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("文件 %s 第 %d-%d 页解析失败: %w", fileName, chunk.PageStart, chunk.PageEnd, parseErr)
					cancel()
				}
				return
			}
			shiftParsedPages(doc, chunk.PageStart)
			results[i] = doc
			done++
			if progress != nil {
				progress(done, len(chunks))
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if firstErr != nil {
		return nil, firstErr
	}
	merged := &parsedDoc{Pages: make([]parsedPage, 0, pageCount)}
	for _, doc := range results {
		merged.Pages = append(merged.Pages, doc.Pages...)
	}
	sort.SliceStable(merged.Pages, func(i, j int) bool { return merged.Pages[i].PageNo < merged.Pages[j].PageNo })
	if len(merged.Pages) != pageCount {
		return nil, fmt.Errorf("文件 %s 解析页数不完整：期望 %d 页，实际 %d 页", fileName, pageCount, len(merged.Pages))
	}
	for i, page := range merged.Pages {
		if page.PageNo != i+1 {
			return nil, fmt.Errorf("文件 %s 解析页码异常：第 %d 个页面页码为 %d", fileName, i+1, page.PageNo)
		}
	}
	return merged, nil
}

// parseReviewChunk 解析单个页块：首轮解析 → 逐页组装 → 稀疏页定向 OCR。返回页码为页块内 1 起始。
func (s *svcImpl) parseReviewChunk(ctx context.Context, chunkPath string, chunkPageStart, expectedPages int, pdfSHA string) (*parsedDoc, error) {
	chunkCacheKey := reviewChunkCacheKey(pdfSHA, chunkPageStart, chunkPageStart+expectedPages-1)
	parsed, err := s.doclingParseWithRetry(ctx, chunkPath, reviewDoclingOptions(chunkCacheKey), expectedPages)
	if err != nil {
		return nil, err
	}
	doc := buildParsedPages(parsed, expectedPages)
	for _, span := range docling.DetectPagesNeedingOCR(parsed, expectedPages, reviewSparsePageChars, docling.DefaultLargePictureAreaRatio) {
		if err := s.ocrSparseSpan(ctx, chunkPath, doc, chunkPageStart, span[0], span[1], pdfSHA); err != nil {
			return nil, fmt.Errorf("第 %d-%d 页 OCR 识别失败: %w", span[0], span[1], err)
		}
	}
	return doc, nil
}

// ocrSparseSpan 对页块内连续的稀疏页 [start, end] 单独做中英文 OCR，结果更完整的页面替换原页。
func (s *svcImpl) ocrSparseSpan(ctx context.Context, chunkPath string, doc *parsedDoc, chunkPageStart, start, end int, pdfSHA string) error {
	spanPath := filepath.Join(filepath.Dir(chunkPath), fmt.Sprintf("%s-ocr-%03d-%03d.pdf",
		strings.TrimSuffix(filepath.Base(chunkPath), filepath.Ext(chunkPath)), start, end))
	if err := utils.ExtractPDFPageRange(chunkPath, spanPath, start, end); err != nil {
		return err
	}
	defer os.Remove(spanPath)
	expected := end - start + 1
	globalStart := chunkPageStart + start - 1
	globalEnd := chunkPageStart + end - 1
	spanCacheKey := reviewChunkCacheKey(pdfSHA, globalStart, globalEnd)
	parsed, err := s.doclingParseWithRetry(ctx, spanPath, reviewDoclingOCROptions(spanCacheKey), expected)
	if err != nil {
		return err
	}
	ocrDoc := buildParsedPages(parsed, expected)
	shiftParsedPages(ocrDoc, start)
	byPage := make(map[int]int, len(doc.Pages))
	for i, page := range doc.Pages {
		byPage[page.PageNo] = i
	}
	for _, page := range ocrDoc.Pages {
		idx, ok := byPage[page.PageNo]
		if !ok {
			continue
		}
		if pageTextChars(page) > pageTextChars(doc.Pages[idx]) {
			doc.Pages[idx] = page
		}
	}
	return nil
}

// doclingParseWithRetry 单次完整解析尝试包含：Docling 请求、状态校验、JSON 反序列化、逐页覆盖校验；
// 任一环节失败整体重试（最多 reviewDoclingAttempts 次），瞬时故障在重试前退避等待。
func (s *svcImpl) doclingParseWithRetry(ctx context.Context, path string, opts *docling.ParseOptions, expectedPages int) (*docling.DoclingDocument, error) {
	var lastErr error
	for attempt := 1; attempt <= reviewDoclingAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		attemptOpts := *opts
		attemptOpts.BypassCache = attempt > 1
		parsed, err := s.doclingParseOnce(ctx, path, &attemptOpts, expectedPages)
		if err == nil {
			return parsed, nil
		}
		lastErr = err
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if attempt < reviewDoclingAttempts && isTransientDoclingError(err) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(reviewDoclingBackoff[attempt-1]):
			}
		}
	}
	return nil, lastErr
}

func (s *svcImpl) doclingParseOnce(ctx context.Context, path string, opts *docling.ParseOptions, expectedPages int) (*docling.DoclingDocument, error) {
	result, err := s.docling.Parse(ctx, path, opts)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, fmt.Errorf("Docling 返回空结果")
	}
	if result.Status != "success" {
		return nil, fmt.Errorf("Docling 解析未完成: %s %+v", result.Status, result.Errors)
	}
	parsed, err := result.ParseDocument()
	if err != nil {
		return nil, fmt.Errorf("读取 Docling 结果失败: %w", err)
	}
	if !doclingCoversEveryPage(parsed, expectedPages) {
		actual := 0
		if parsed != nil {
			actual = len(parsed.Pages)
		}
		return nil, fmt.Errorf("Docling 页数不完整：期望 %d 页，实际 %d 页", expectedPages, actual)
	}
	return parsed, nil
}

// isTransientDoclingError 超时、连接/网络错误、限流与服务端 5xx 值得退避重试。
func isTransientDoclingError(err error) bool {
	if err == nil {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{"timed out", "timeout", "connection", "status=429", "status=500", "status=502", "status=503", "status=504", "api call failed"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func doclingCoversEveryPage(doc *docling.DoclingDocument, expected int) bool {
	if doc == nil || expected <= 0 || len(doc.Pages) != expected {
		return false
	}
	for page := 1; page <= expected; page++ {
		if _, exists := doc.Pages[strconv.Itoa(page)]; !exists {
			return false
		}
	}
	return true
}

// ── 4. 逐页组装 ────────────────────────────────────────────────

// buildParsedPages 把 Docling 结果组装为逐页文本与页块：PDF 的每一页都生成页面记录（含尺寸），
// 正文按坐标还原阅读顺序，表格以结构化网格追加，页眉页脚等装饰层文本单独落块（暗标版式检查需要）。
func buildParsedPages(parsed *docling.DoclingDocument, expectedPages int) *parsedDoc {
	doc := &parsedDoc{Pages: make([]parsedPage, 0, expectedPages)}
	index := make(map[int]int, expectedPages)
	for pageNo := 1; pageNo <= expectedPages; pageNo++ {
		page := parsedPage{PageNo: pageNo}
		if info, ok := parsed.Pages[strconv.Itoa(pageNo)]; ok {
			page.Width, page.Height = info.Size.Width, info.Size.Height
		}
		index[pageNo] = len(doc.Pages)
		doc.Pages = append(doc.Pages, page)
	}
	for _, pt := range parsed.ToPageTexts() {
		idx, ok := index[pt.PageNum]
		if !ok {
			continue
		}
		page := &doc.Pages[idx]
		var sb strings.Builder
		for itemIdx, item := range pt.Items {
			if strings.TrimSpace(item.Text) == "" {
				continue
			}
			blockType := "text"
			switch strings.ToLower(strings.TrimSpace(item.Label)) {
			case "title", "section_header", "page_header":
				blockType = "title"
			case "table":
				blockType = "table"
			}
			page.Blocks = append(page.Blocks, parsedBlock{
				PageNo: pt.PageNum, Type: blockType, Content: item.Text,
				Left: item.BBox.L, Top: item.BBox.T,
				Width:     item.BBox.R - item.BBox.L,
				Height:    item.BBox.B - item.BBox.T,
				SortOrder: int32(itemIdx),
			})
			sb.WriteString(item.Text)
			sb.WriteString("\n")
		}
		page.Content = strings.TrimSpace(sb.String())
	}
	appendParsedTables(doc, parsed.Tables)
	for _, item := range parsed.Texts {
		layer := strings.ToLower(strings.TrimSpace(item.ContentLayer))
		label := strings.ToLower(strings.TrimSpace(item.Label))
		isFurniture := layer == "furniture" || label == "page_header" || label == "page_footer"
		if !isFurniture || len(item.Prov) == 0 || strings.TrimSpace(item.Text) == "" {
			continue
		}
		pageNo := item.Prov[0].PageNo
		if idx, ok := index[pageNo]; ok {
			doc.Pages[idx].Blocks = append(doc.Pages[idx].Blocks, parsedBlock{
				PageNo: pageNo, Type: "furniture", Content: item.Text, SortOrder: 9000,
			})
		}
	}
	return doc
}

// appendParsedTables 将 Docling 表格以“行 | 分隔”文本追加到所在页正文，并保存结构化网格。
func appendParsedTables(doc *parsedDoc, tables []docling.TableItem) {
	for _, table := range tables {
		if len(table.Prov) == 0 {
			continue
		}
		gridRows := make([][]string, 0, len(table.Data.Grid))
		lines := make([]string, 0, len(table.Data.Grid))
		for _, row := range table.Data.Grid {
			cells := make([]string, 0, len(row))
			nonEmpty := false
			for _, cell := range row {
				val := strings.TrimSpace(cell.Text)
				if val != "" {
					nonEmpty = true
				}
				cells = append(cells, val)
			}
			if nonEmpty {
				gridRows = append(gridRows, cells)
				lines = append(lines, strings.Join(cells, " | "))
			}
		}
		if len(lines) == 0 && len(table.Data.TableCells) > 0 {
			cells := make([]string, 0, len(table.Data.TableCells))
			for _, cell := range table.Data.TableCells {
				if value := strings.TrimSpace(cell.Text); value != "" {
					cells = append(cells, value)
				}
			}
			if len(cells) > 0 {
				gridRows = append(gridRows, cells)
				lines = append(lines, strings.Join(cells, " | "))
			}
		}
		if len(lines) == 0 {
			continue
		}
		pageNo := table.Prov[0].PageNo
		index := -1
		for i := range doc.Pages {
			if doc.Pages[i].PageNo == pageNo {
				index = i
				break
			}
		}
		if index < 0 {
			doc.Pages = append(doc.Pages, parsedPage{PageNo: pageNo})
			index = len(doc.Pages) - 1
		}
		payload := StructuredTablePayload{PageNo: pageNo, Headers: []string{}, Rows: [][]string{}}
		if len(gridRows) > 0 {
			payload.Headers = gridRows[0]
			if len(gridRows) > 1 {
				payload.Rows = gridRows[1:]
			}
		}
		tableRaw, _ := jsonMarshal(payload)
		text := strings.Join(lines, "\n")
		doc.Pages[index].Content = strings.TrimSpace(doc.Pages[index].Content + "\n" + text)
		doc.Pages[index].Blocks = append(doc.Pages[index].Blocks, parsedBlock{
			PageNo: pageNo, Type: "table", Content: text, TableJSON: tableRaw,
		})
	}
	sort.Slice(doc.Pages, func(i, j int) bool { return doc.Pages[i].PageNo < doc.Pages[j].PageNo })
}

// ── 5. 稀疏页识别与页码平移 ─────────────────────────────────────

func pageTextChars(page parsedPage) int {
	return len([]rune(strings.TrimSpace(page.Content)))
}

// sparsePageSpans 返回文本层字数低于阈值的页面，按连续页码合并为 [start, end] 区间（页块内页码）。
func sparsePageSpans(doc *parsedDoc, minChars int) [][2]int {
	spans := make([][2]int, 0)
	for _, page := range doc.Pages {
		if pageTextChars(page) >= minChars {
			continue
		}
		if n := len(spans); n > 0 && spans[n-1][1] == page.PageNo-1 {
			spans[n-1][1] = page.PageNo
			continue
		}
		spans = append(spans, [2]int{page.PageNo, page.PageNo})
	}
	return spans
}

// shiftParsedPages 将页块内页码（1 起始）平移为原文件页码。
func shiftParsedPages(doc *parsedDoc, firstPage int) {
	for i := range doc.Pages {
		doc.Pages[i].PageNo += firstPage - 1
		for j := range doc.Pages[i].Blocks {
			doc.Pages[i].Blocks[j].PageNo += firstPage - 1
		}
	}
}
