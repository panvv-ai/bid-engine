package bidreview

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bid-engine/pkg/db/model"
)

// ================================================================
// 规范与版式确定性扫描（明暗标通用规范 + 暗标防泄露叠加）
// ================================================================

var (
	phoneRe   = regexp.MustCompile(`(?:^|[^0-9])(1[3-9][0-9]{9})(?:[^0-9]|$)`)
	emailRe   = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	usccRe    = regexp.MustCompile(`[0-9A-HJ-NPQRTUWXY]{18}`)
	siteRe    = regexp.MustCompile(`(?i)(?:https?://|www\.)[A-Za-z0-9.\-/_%?=&#]+`)
	companyRe = regexp.MustCompile(`[\p{Han}A-Za-z0-9（）()]{2,30}(?:有限公司|股份有限公司|集团|事务所|研究院)`)

	// 明暗标通用模板占位符与未替换痕迹
	placeholderRe = regexp.MustCompile(`(?:(?i:X{3,}|TBD|TODO)|×{3,}|待补充|待填写|待完善|待定|请在此处|请填写|请输入|202[Xx×]年|详见第\s*[Xx×?？]+\s*页|【\s*(?:待|请|此处)[^】]{0,20}】|\[\s*(?:待|请|此处)[^\]]{0,20}\])`)
	// 明显过时的模板年份（排除历史业绩/合同上下文后报警）
	yearMentionsRe = regexp.MustCompile(`(20[12][0-9])\s*年`)
	// 目录行：章节标题 + 点线引导符/空格 + 末尾页码
	tocLineRe = regexp.MustCompile(`^([^\n]{2,60}?)(?:\.{2,}|…{2,}|\s{2,})(\d{1,4})$`)
)

// runFormatScanStage 执行规范与版式扫描（对清单中的 format 维度项产出结论）
func (s *svcImpl) runFormatScanStage(ctx context.Context, proj *model.BidReviewV2Project) (int32, error) {
	items, err := s.repo.GetChecklistItems(ctx, proj.ID)
	if err != nil {
		return 0, err
	}
	formatItems := make([]*model.BidReviewV2ChecklistItem, 0, len(items))
	for _, it := range items {
		if it.Dimension == DimensionFormat {
			formatItems = append(formatItems, it)
		}
	}
	if len(formatItems) == 0 {
		return 0, nil
	}

	files, err := s.repo.GetFilesByProjectAndType(ctx, proj.ID, "bid")
	if err != nil {
		return 0, err
	}
	if len(files) == 0 {
		return 0, fmt.Errorf("审核项目缺少投标文件")
	}
	fileMap := make(map[int64]*model.BidReviewV2File, len(files))
	for _, f := range files {
		fileMap[f.ID] = f
	}

	pages, pageCount, err := s.loadBidPages(ctx, files)
	if err != nil {
		return 0, err
	}
	companyName := ""
	if name, cErr := s.repo.GetCompanyName(ctx, proj.UserCompanyID); cErr == nil {
		companyName = strings.TrimSpace(name)
	}

	done := int32(0)
	for _, item := range formatItems {
		var result verdictResult
		var evidences []*model.BidReviewV2Evidence
		switch item.ItemKey {
		case "format:placeholder_residual":
			result, evidences = scanPlaceholderResidual(pages, fileMap, proj.ID, time.Now().Year())
		case "format:blank_scan_pages":
			result, evidences = scanBlankAndScanPages(pages, fileMap, proj.ID, pageCount)
		case "format:toc_page_match":
			result, evidences = scanTocPageMatch(pages, fileMap, proj.ID)
		case "format:identity_terms":
			result, evidences = scanIdentityTerms(pages, companyName, fileMap, proj.ID)
		case "format:header_footer":
			result, evidences = s.scanHeaderFooter(ctx, pages, fileMap, proj.ID)
		case "format:layout_consistency":
			result, evidences = scanAnonymousRepeatedLines(pages, fileMap, proj.ID)
		default:
			continue
		}
		result.Engine = "rule"
		result.Severity = firstNonEmpty(result.Severity, item.Severity)
		if err := s.persistVerdict(ctx, proj, item, result, evidences...); err != nil {
			return done, err
		}
		done++
	}
	return done, nil
}

// loadBidPages 载入投标文件全部页面（含文件引用，用于证据定位）
func (s *svcImpl) loadBidPages(ctx context.Context, files []*model.BidReviewV2File) ([]*model.BidReviewV2DocumentPage, int, error) {
	all := make([]*model.BidReviewV2DocumentPage, 0)
	for _, f := range files {
		rows, err := s.repo.GetPagesByFileRange(ctx, f.ID, 1, int32(maxInt32(f.PageCount, 100000)))
		if err != nil {
			return nil, 0, err
		}
		all = append(all, rows...)
	}
	return all, len(all), nil
}

// scanPlaceholderResidual 明暗标通用：扫描未替换模板占位符与明显过时的模板落款年份。
func scanPlaceholderResidual(pages []*model.BidReviewV2DocumentPage, files map[int64]*model.BidReviewV2File, projectID int64, currentYear int) (verdictResult, []*model.BidReviewV2Evidence) {
	evidences := make([]*model.BidReviewV2Evidence, 0, 10)
	placeholderHits := 0
	outdatedYearHits := 0

	addEv := func(p *model.BidReviewV2DocumentPage, quote string, score float64) {
		if len(evidences) >= 10 {
			return
		}
		name := ""
		if f, ok := files[p.FileID]; ok && f != nil {
			name = f.FileName
		}
		evidences = append(evidences, &model.BidReviewV2Evidence{
			ProjectID: projectID, Side: "bid", FileID: p.FileID, FileName: name,
			PageNo: p.PageNo, Quote: truncateRunes(quote, 200), MatchScore: score,
		})
	}

	for _, p := range pages {
		text := strings.TrimSpace(p.Content)
		if text == "" {
			continue
		}
		lines := strings.Split(text, "\n")
		isHistoryPage := containsAny(text, []string{"类似项目业绩", "历史业绩", "业绩一览表", "合同签订日期", "中标通知书", "财务审计报告", "营业执照", "成立日期"})
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			if m := placeholderRe.FindString(trimmed); m != "" {
				placeholderHits++
				addEv(p, trimmed, 3)
				continue
			}
			// 仅在非业绩/资质/审计页的落款或承诺行检查明显过时年份（早于当前年 2 年以上）
			if !isHistoryPage && containsAny(trimmed, []string{"投标日期", "签署日期", "日期：", "投标函", "致：", "本投标文件"}) {
				for _, ym := range yearMentionsRe.FindAllStringSubmatch(trimmed, -1) {
					if len(ym) < 2 {
						continue
					}
					yr, err := strconv.Atoi(ym[1])
					if err == nil && yr <= currentYear-2 {
						outdatedYearHits++
						addEv(p, trimmed, 2)
						break
					}
				}
			}
		}
	}

	switch {
	case placeholderHits > 0:
		return verdictResult{
			Status: FindingError, Severity: "high",
			Reason:     fmt.Sprintf("投标文件正文中检出 %d 处未替换的模板占位符或待填痕迹（如 XXX/待补充/202X年/详见第X页），另检出 %d 处疑似过时模板年份。", placeholderHits, outdatedYearHits),
			Suggestion: "逐页定位并替换全部模板占位符与待填提示，确认无历史模板残留后重新导出投标文件。",
			Confidence: "high",
		}, evidences
	case outdatedYearHits > 0:
		return verdictResult{
			Status: FindingWarning, Severity: "medium",
			Reason:     fmt.Sprintf("在非业绩/证照页的签署或投标函语境中检出 %d 处早于当前年份的疑似过时模板日期，需人工核实。", outdatedYearHits),
			Suggestion: "核对落款、投标函与承诺书日期是否沿用了旧项目模板年份并及时修正。",
			Confidence: "medium",
		}, evidences
	default:
		return verdictResult{
			Status: FindingPass, Severity: "low",
			Reason:     "全书文本层未检出未替换模板占位符（XXX/待补充/202X 等）或明显过时的落款年份残留。",
			Suggestion: "无需整改。",
			Confidence: "high",
		}, nil
	}
}

// scanBlankAndScanPages 明暗标通用：统计空白页与无文本层扫描页占比并给出具体页码。
func scanBlankAndScanPages(pages []*model.BidReviewV2DocumentPage, files map[int64]*model.BidReviewV2File, projectID int64, pageCount int) (verdictResult, []*model.BidReviewV2Evidence) {
	if pageCount == 0 {
		return verdictResult{
			Status: FindingWarning, Severity: "low",
			Reason: "未解析到投标文件页面，无法统计文本层覆盖率。", Suggestion: "请确认投标文件可正常解析。", Confidence: "low",
		}, nil
	}
	emptyPages := make([]*model.BidReviewV2DocumentPage, 0)
	pageNums := make([]string, 0)
	for _, p := range pages {
		if len([]rune(strings.TrimSpace(p.Content))) < 12 {
			emptyPages = append(emptyPages, p)
			if len(pageNums) < 12 {
				pageNums = append(pageNums, fmt.Sprintf("P%d", p.PageNo))
			}
		}
	}
	ratio := float64(len(emptyPages)) / float64(pageCount)
	evidences := make([]*model.BidReviewV2Evidence, 0, 8)
	for _, p := range emptyPages {
		if len(evidences) >= 8 {
			break
		}
		name := ""
		if f, ok := files[p.FileID]; ok && f != nil {
			name = f.FileName
		}
		evidences = append(evidences, &model.BidReviewV2Evidence{
			ProjectID: projectID, Side: "bid", FileID: p.FileID, FileName: name,
			PageNo: p.PageNo, Quote: "（该页无有效文本层，可能为空白页、纯图片或扫描件）", MatchScore: 1,
		})
	}
	if len(emptyPages) == 0 {
		return verdictResult{
			Status: FindingPass, Severity: "low",
			Reason:     fmt.Sprintf("全部 %d 页均包含有效文本层，未发现空白页或纯图片无文本层页面。", pageCount),
			Suggestion: "无需整改。",
			Confidence: "high",
		}, nil
	}
	suffix := ""
	if len(emptyPages) > len(pageNums) {
		suffix = " 等"
	}
	if ratio >= 0.15 || len(emptyPages) >= 5 {
		return verdictResult{
			Status: FindingWarning, Severity: "low",
			Reason:     fmt.Sprintf("共 %d/%d 页（%.0f%%）无有效文本层（%s%s），可能为空白页或证照/附件扫描图片，AI 无法直接读取其正文内容。", len(emptyPages), pageCount, ratio*100, strings.Join(pageNums, "、"), suffix),
			Suggestion: "请人工逐页核对上述扫描页内容清晰度、盖章完整性及是否误夹空白页。",
			Confidence: "high",
		}, evidences
	}
	return verdictResult{
		Status: FindingPass, Severity: "low",
		Reason:     fmt.Sprintf("文本层覆盖良好（%d/%d 页有有效文本），仅 %d 页（%s）为扫描件/图片页。", pageCount-len(emptyPages), pageCount, len(emptyPages), strings.Join(pageNums, "、")),
		Suggestion: "建议人工快速确认少量扫描图片页清晰可读、无倒置或漏章。",
		Confidence: "high",
	}, evidences
}

type tocEntry struct {
	tocPage      *model.BidReviewV2DocumentPage
	title        string
	declaredPage int
	rawLine      string
}

// scanTocPageMatch 明暗标通用：抽样校验目录标注页码与正文标题实际页码的一致性。
func scanTocPageMatch(pages []*model.BidReviewV2DocumentPage, files map[int64]*model.BidReviewV2File, projectID int64) (verdictResult, []*model.BidReviewV2Evidence) {
	if len(pages) == 0 {
		return verdictResult{Status: FindingNA, Severity: "low", Reason: "无投标页面，跳过目录页码检查。", Confidence: "low"}, nil
	}
	entries := make([]tocEntry, 0, 20)
	tocPageNos := map[int32]bool{}
	for _, p := range pages {
		if !isTOCPage(int(p.PageNo), p.Content) {
			continue
		}
		tocPageNos[p.PageNo] = true
		for _, line := range strings.Split(p.Content, "\n") {
			trimmed := strings.TrimSpace(line)
			m := tocLineRe.FindStringSubmatch(trimmed)
			if len(m) < 3 {
				continue
			}
			title := strings.TrimSpace(strings.TrimRight(m[1], ".…· "))
			num, err := strconv.Atoi(m[2])
			if err != nil || num <= 0 || len([]rune(title)) < 3 {
				continue
			}
			entries = append(entries, tocEntry{tocPage: p, title: title, declaredPage: num, rawLine: trimmed})
			if len(entries) >= 24 {
				break
			}
		}
		if len(entries) >= 24 {
			break
		}
	}
	if len(entries) < 2 {
		return verdictResult{
			Status: FindingNA, Severity: "low",
			Reason:     "未在投标文件前序页识别到标准带页码目录，暂跳过目录页码一致性抽检。",
			Suggestion: "如招标文件要求编制目录与连续页码，请人工核对目录与正文页码对应关系。",
			Confidence: "medium",
		}, nil
	}

	normalizeTitle := func(s string) string {
		r := strings.NewReplacer(" ", "", "\t", "", "\u3000", "", "、", "", "：", "", ":", "", "。", "", "（", "", "）", "", "(", "", ")", "")
		return strings.ToLower(r.Replace(s))
	}

	// 为每个目录项查找正文中实际首次出现页码，并计算“实际页 - 目录页”偏移量分布
	type matchedEntry struct {
		entry      tocEntry
		actualPage *model.BidReviewV2DocumentPage
		offset     int
	}
	matched := make([]matchedEntry, 0, len(entries))
	offsetCount := map[int]int{}
	for _, e := range entries {
		needle := normalizeTitle(e.title)
		if len([]rune(needle)) < 3 {
			continue
		}
		for _, p := range pages {
			if tocPageNos[p.PageNo] {
				continue
			}
			if strings.Contains(normalizeTitle(p.Content), needle) {
				off := int(p.PageNo) - e.declaredPage
				matched = append(matched, matchedEntry{entry: e, actualPage: p, offset: off})
				offsetCount[off]++
				break
			}
		}
	}
	if len(matched) < 2 {
		return verdictResult{
			Status: FindingPass, Severity: "low",
			Reason:     fmt.Sprintf("已识别目录项 %d 条，因标题格式差异未能完成足够样本自动定位，暂未发现明显页码错位。", len(entries)),
			Suggestion: "封标前建议快速抽查目录页码是否随最后一次排版同步更新。",
			Confidence: "low",
		}, nil
	}

	// 允许封面/目录导致的统一恒定偏移（取众数偏移作为基准）
	baseOffset, bestCnt := 0, 0
	for off, cnt := range offsetCount {
		if cnt > bestCnt {
			baseOffset, bestCnt = off, cnt
		}
	}
	mismatches := make([]matchedEntry, 0)
	for _, m := range matched {
		if math.Abs(float64(m.offset-baseOffset)) >= 2 {
			mismatches = append(mismatches, m)
		}
	}
	if len(mismatches) == 0 {
		return verdictResult{
			Status: FindingPass, Severity: "low",
			Reason:     fmt.Sprintf("抽检 %d 条目录章节，目录标注页码与正文实际页码一致（统一前序偏移 %d 页）。", len(matched), baseOffset),
			Suggestion: "无需整改。",
			Confidence: "high",
		}, nil
	}

	evidences := make([]*model.BidReviewV2Evidence, 0, 6)
	descParts := make([]string, 0, 3)
	for _, mm := range mismatches {
		if len(descParts) < 3 {
			descParts = append(descParts, fmt.Sprintf("“%s”目录标 P%d、实际位于 P%d", truncateRunes(mm.entry.title, 20), mm.entry.declaredPage, mm.actualPage.PageNo))
		}
		if len(evidences) < 6 {
			tocFile := ""
			if f, ok := files[mm.entry.tocPage.FileID]; ok && f != nil {
				tocFile = f.FileName
			}
			evidences = append(evidences, &model.BidReviewV2Evidence{
				ProjectID: projectID, Side: "bid", FileID: mm.entry.tocPage.FileID, FileName: tocFile,
				PageNo: mm.entry.tocPage.PageNo, Quote: truncateRunes("目录：" + mm.entry.rawLine, 200), MatchScore: 2,
			})
			actFile := ""
			if f, ok := files[mm.actualPage.FileID]; ok && f != nil {
				actFile = f.FileName
			}
			evidences = append(evidences, &model.BidReviewV2Evidence{
				ProjectID: projectID, Side: "bid", FileID: mm.actualPage.FileID, FileName: actFile,
				PageNo: mm.actualPage.PageNo, Quote: truncateRunes("正文实际命中标题：" + mm.entry.title, 200), MatchScore: 2,
			})
		}
	}
	return verdictResult{
		Status: FindingWarning, Severity: "low",
		Reason:     fmt.Sprintf("抽检 %d 条目录章节中发现 %d 处页码偏移异常（如 %s），疑似修改正文后未刷新目录域。", len(matched), len(mismatches), strings.Join(descParts, "；")),
		Suggestion: "在 Word/WPS 中右键目录选择“更新整个目录”并重新导出 PDF。",
		Confidence: "medium",
	}, evidences
}

// scanIdentityTerms 暗标身份信息关键词扫描（公司名 + 电话/邮箱/信用代码/网址）
func scanIdentityTerms(pages []*model.BidReviewV2DocumentPage, companyName string, files map[int64]*model.BidReviewV2File, projectID int64) (verdictResult, []*model.BidReviewV2Evidence) {
	evidences := make([]*model.BidReviewV2Evidence, 0, 6)
	hardHits, softHits := 0, 0

	addEvidence := func(p *model.BidReviewV2DocumentPage, quote string, score float64) {
		name := ""
		if f, ok := files[p.FileID]; ok && f != nil {
			name = f.FileName
		}
		evidences = append(evidences, &model.BidReviewV2Evidence{
			ProjectID: projectID, Side: "bid", FileID: p.FileID, FileName: name,
			PageNo: p.PageNo, Quote: truncateRunes(quote, 200), MatchScore: score,
		})
	}

	companyProbe := strings.TrimSpace(companyName)
	for _, p := range pages {
		text := strings.TrimSpace(p.Content)
		if text == "" {
			continue
		}
		if companyProbe != "" && strings.Contains(text, companyProbe) {
			hardHits++
			addEvidence(p, companyProbe, 3)
		}
		if m := usccRe.FindString(text); m != "" {
			hardHits++
			addEvidence(p, m, 3)
		}
		if m := companyRe.FindString(text); m != "" {
			softHits++
			addEvidence(p, m, 2)
		}
		if m := phoneRe.FindStringSubmatch(text); len(m) > 1 {
			softHits++
			addEvidence(p, m[1], 2)
		}
		if m := emailRe.FindString(text); m != "" {
			softHits++
			addEvidence(p, m, 2)
		}
		if m := siteRe.FindString(text); m != "" {
			softHits++
			addEvidence(p, m, 1)
		}
		if len(evidences) >= 8 {
			break
		}
	}

	switch {
	case hardHits > 0:
		return verdictResult{
			Status: FindingError, Severity: "high",
			Reason:     fmt.Sprintf("正文中命中投标人身份硬证据 %d 处（投标人名称或统一社会信用代码），暗标评审下存在被识别风险。", hardHits),
			Suggestion: "删除或脱敏相关身份信息（名称、简称、信用代码、公章、签字）后重新导出并复检。",
			Confidence: "high",
		}, evidences
	case softHits > 0:
		return verdictResult{
			Status: FindingWarning, Severity: "medium",
			Reason:     fmt.Sprintf("正文中命中疑似身份信息 %d 处（可能包含公司名、电话、邮箱或网址），需人工确认是否构成暗标泄露。", softHits),
			Suggestion: "逐处确认并清理与投标人身份相关的信息（尤其是联系方式与企业称谓）。",
			Confidence: "medium",
		}, evidences
	default:
		return verdictResult{
			Status: FindingPass, Severity: "low",
			Reason:     "未在投标文件正文中扫描到投标人名称、联系方式或统一社会信用代码等身份信息。",
			Suggestion: "无需整改；如后续替换正文，请重新复检该项。",
			Confidence: "medium",
		}, nil
	}
}

// scanHeaderFooter 暗标页眉/页脚（Docling furniture 层）与跨页重复行检查
func (s *svcImpl) scanHeaderFooter(ctx context.Context, pages []*model.BidReviewV2DocumentPage, files map[int64]*model.BidReviewV2File, projectID int64) (verdictResult, []*model.BidReviewV2Evidence) {
	evidences := make([]*model.BidReviewV2Evidence, 0, 6)
	blocks, err := s.repo.GetBlocksByProjectType(ctx, projectID, "furniture", 50)
	if err != nil {
		s.logger.Warnw("读取页眉页脚块失败", "project_id", projectID, "err", err)
	}
	furnitureCount := 0
	sample := ""
	for _, b := range blocks {
		text := strings.TrimSpace(b.Content)
		if text == "" {
			continue
		}
		furnitureCount++
		if sample == "" {
			sample = text
		}
		name := ""
		if f, ok := files[b.FileID]; ok && f != nil {
			name = f.FileName
		}
		evidences = append(evidences, &model.BidReviewV2Evidence{
			ProjectID: projectID, Side: "bid", FileID: b.FileID, FileName: name,
			PageNo: b.PageNo, Quote: truncateRunes(text, 200), MatchScore: 2,
		})
		if len(evidences) >= 6 {
			break
		}
	}

	repeated := repeatedLineRatio(pages)
	switch {
	case furnitureCount > 0:
		return verdictResult{
			Status: FindingWarning, Severity: "medium",
			Reason:     fmt.Sprintf("检测到页眉/页脚装饰层文本 %d 处（示例：%s），暗标评审下需要确认其中不含投标人身份信息。", furnitureCount, truncateRunes(sample, 60)),
			Suggestion: "清理页眉页脚中的公司名称、项目编号或个人署名后再导出。",
			Confidence: "medium",
		}, evidences
	case repeated.ratio >= 0.5 && repeated.line != "":
		return verdictResult{
			Status: FindingWarning, Severity: "low",
			Reason:     fmt.Sprintf("检测到贯穿全文的重复行（出现于 %.0f%% 页面，示例：%s），可能是页眉页脚或水印线索。", repeated.ratio*100, truncateRunes(repeated.line, 60)),
			Suggestion: "确认该重复行是否为版式水印；暗标项目建议去除。",
			Confidence: "low",
		}, evidences
	default:
		return verdictResult{
			Status: FindingPass, Severity: "low",
			Reason:     "未检测到页眉/页脚身份信息或异常重复版式线索。",
			Suggestion: "无需整改。",
			Confidence: "medium",
		}, nil
	}
}

// scanAnonymousRepeatedLines 暗标跨页重复标识行检查
func scanAnonymousRepeatedLines(pages []*model.BidReviewV2DocumentPage, files map[int64]*model.BidReviewV2File, projectID int64) (verdictResult, []*model.BidReviewV2Evidence) {
	if len(pages) == 0 {
		return verdictResult{Status: FindingNA, Severity: "low", Reason: "未解析到投标页面。", Confidence: "low"}, nil
	}
	repeated := repeatedLineRatio(pages)
	if repeated.ratio >= 0.5 && repeated.line != "" {
		evidences := make([]*model.BidReviewV2Evidence, 0, 4)
		for _, p := range pages {
			if strings.Contains(p.Content, repeated.line) {
				name := ""
				if f, ok := files[p.FileID]; ok && f != nil {
					name = f.FileName
				}
				evidences = append(evidences, &model.BidReviewV2Evidence{
					ProjectID: projectID, Side: "bid", FileID: p.FileID, FileName: name,
					PageNo: p.PageNo, Quote: truncateRunes(repeated.line, 200), MatchScore: 2,
				})
				if len(evidences) >= 4 {
					break
				}
			}
		}
		return verdictResult{
			Status: FindingWarning, Severity: "low",
			Reason:     fmt.Sprintf("检测到贯穿全书的重复标识行（出现于 %.0f%% 页面，示例：%s），暗标评审下可能构成隐性标识线索。", repeated.ratio*100, truncateRunes(repeated.line, 60)),
			Suggestion: "确认该重复行是否为模板水印、文档标题页眉或公司口号，暗标项目建议彻底移除。",
			Confidence: "medium",
		}, evidences
	}
	return verdictResult{
		Status: FindingPass, Severity: "low",
		Reason:     "未检测到贯穿全书的异常重复标识行。",
		Suggestion: "无需整改。",
		Confidence: "medium",
	}, nil
}

type repeatedLineResult struct {
	line  string
	ratio float64
}

// repeatedLineRatio 统计跨页重复行（长度 >= 6 的同一行出现在 50% 以上页面）
func repeatedLineRatio(pages []*model.BidReviewV2DocumentPage) repeatedLineResult {
	if len(pages) == 0 {
		return repeatedLineResult{}
	}
	counter := map[string]int{}
	for _, p := range pages {
		seen := map[string]struct{}{}
		for _, line := range strings.Split(p.Content, "\n") {
			line = strings.TrimSpace(line)
			if len([]rune(line)) < 6 {
				continue
			}
			if _, dup := seen[line]; dup {
				continue
			}
			seen[line] = struct{}{}
			counter[line]++
		}
	}
	best := ""
	bestCount := 0
	for line, count := range counter {
		if count > bestCount {
			best, bestCount = line, count
		}
	}
	if best == "" {
		return repeatedLineResult{}
	}
	return repeatedLineResult{line: best, ratio: float64(bestCount) / float64(len(pages))}
}

func maxInt32(a int32, b int32) int32 {
	if a > b {
		return a
	}
	return b
}
