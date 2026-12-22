package bidreview

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"bid-engine/pkg/db/model"
)

// ================================================================
// 报价表确定性算术复核引擎（0 幻觉定点分值计算）
// 覆盖：
//   1. 单价 × 数量 = 合价（逐行校验，容差 0.01 元）
//   2. Σ分项合价 = 表内小计/总计（分层聚合防重复累加）
//   3. 中文大写金额 ↔ 小写数值精确换算比对
//   4. 识别出的总报价 vs 招标最高限价/预算校验
// ================================================================

type arithmeticIssue struct {
	Kind      string // row_mul / sum_mismatch / chinese_mismatch / exceed_ceiling
	FileID    int64
	FileName  string
	PageNo    int32
	Quote     string
	Detail    string
	Expected  float64
	Actual    float64
	Diff      float64
}

type arithmeticScanReport struct {
	CheckedTables    int
	CheckedRows      int
	DetectedTotals   []float64
	Issues           []arithmeticIssue
	CeilingAmount    float64
	HasCeiling       bool
	Facts            []*model.BidReviewV2FactLedger
}

var (
	numTokenRe          = regexp.MustCompile(`[-+]?\d{1,3}(?:,\d{3})*(?:\.\d+)?|[-+]?\d+(?:\.\d+)?`)
	chineseAmountPairRe = regexp.MustCompile(`(?:大写[：:\s]*)?(?:人民币\s*)?([零壹贰叁肆伍陆柒捌玖拾佰仟万亿圆元角分整正]{2,36})`)
	lowercaseAmountRe   = regexp.MustCompile(`(?:小写|总价|总报价|合计|总计|投标报价)[：:\s]*(?:人民币|￥|¥|RMB)?\s*([0-9,]+(?:\.[0-9]{1,4})?)\s*(万元|元)?`)
)

// runArithmeticScan 执行报价表确定性算术复核、大小写换算与最高限价校验。
func runArithmeticScan(
	projectID int64,
	pages []*model.BidReviewV2DocumentPage,
	tableBlocks []*model.BidReviewV2DocumentBlock,
	files map[int64]*model.BidReviewV2File,
	snap *analysisSnapshot,
) (verdictResult, []*model.BidReviewV2Evidence, arithmeticScanReport) {
	report := arithmeticScanReport{}
	if snap != nil {
		if ceilingRaw := snapshotBaselineValue(snap, "total_ceiling_amount"); ceilingRaw != "" {
			if val, ok := parseAmountYuan(ceilingRaw); ok && val > 0 {
				report.CeilingAmount = val
				report.HasCeiling = true
			}
		} else if budgetRaw := snapshotBaselineValue(snap, "total_budget_amount"); budgetRaw != "" {
			if val, ok := parseAmountYuan(budgetRaw); ok && val > 0 {
				report.CeilingAmount = val
				report.HasCeiling = true
			}
		}
	}

	fileNameOf := func(fileID int64) string {
		if f, ok := files[fileID]; ok && f != nil {
			return f.FileName
		}
		return ""
	}

	// 1. 扫描结构化报价表（来自 bid_review_v2_document_block.table_json）
	for _, blk := range tableBlocks {
		if strings.TrimSpace(blk.TableJSON) == "" {
			continue
		}
		var tbl StructuredTablePayload
		if err := json.Unmarshal([]byte(blk.TableJSON), &tbl); err != nil {
			continue
		}
		if len(tbl.Headers) < 3 || len(tbl.Rows) == 0 {
			continue
		}
		cols := detectPriceTableColumns(tbl.Headers)
		if !cols.isPriceTable() {
			continue
		}
		report.CheckedTables++
		fname := fileNameOf(blk.FileID)
		unitScale := cols.unitScale
		rowSum := 0.0
		rowSumCount := 0
		subtotals := make([]float64, 0)
		subtotalSeen := false
		grandTotal := 0.0
		grandTotalRow := ""

		for rIdx, row := range tbl.Rows {
			rowText := strings.TrimSpace(strings.Join(row, " | "))
			if rowText == "" {
				continue
			}
			firstCell := strings.TrimSpace(cellAt(row, 0))
			rowJoined := strings.Join(row, " ")
			isGrandTotal := isGrandTotalRow(rowJoined)
			isSubTotal := !isGrandTotal && isSubTotalRow(rowJoined)

			if isGrandTotal {
				if val, ok := extractRowAmount(row, cols.totalCol, unitScale); ok && val > 0 {
					grandTotal = val
					grandTotalRow = rowText
					report.DetectedTotals = append(report.DetectedTotals, val)
					report.Facts = append(report.Facts, &model.BidReviewV2FactLedger{
						ProjectID:       projectID,
						FactCategory:    "price",
						FactKey:         "bid_total_price",
						RawValue:        truncateRunes(rowText, 200),
						NormalizedValue: fmt.Sprintf("%.2f元", val),
						FileID:          blk.FileID,
						FileName:        fname,
						PageNo:          blk.PageNo,
						Quote:           truncateRunes(rowText, 180),
						SectionHint:     "报价表总计",
						SourceEngine:    "rule",
					})
				}
				continue
			}
			if isSubTotal {
				if val, ok := extractRowAmount(row, cols.totalCol, unitScale); ok && val > 0 {
					subtotals = append(subtotals, val)
					subtotalSeen = true
				}
				continue
			}

			// 普通分项行：校验 单价 × 数量 = 合价
			if cols.unitPriceCol >= 0 && cols.qtyCol >= 0 && cols.totalCol >= 0 {
				up, okUP := parsePureNumber(cellAt(row, cols.unitPriceCol))
				qty, okQty := parsePureNumber(cellAt(row, cols.qtyCol))
				tot, okTot := parsePureNumber(cellAt(row, cols.totalCol))
				if okUP && okQty && okTot && up > 0 && qty > 0 && tot > 0 {
					report.CheckedRows++
					expected := round2(up * qty)
					actual := round2(tot)
					diff := round2(actual - expected)
					if math.Abs(diff) > 0.015 {
						label := firstNonEmpty(cellAt(row, cols.nameCol), firstCell, fmt.Sprintf("第%d行", rIdx+1))
						report.Issues = append(report.Issues, arithmeticIssue{
							Kind: "row_mul", FileID: blk.FileID, FileName: fname, PageNo: blk.PageNo,
							Quote:    truncateRunes(rowText, 180),
							Expected: expected * unitScale, Actual: actual * unitScale, Diff: diff * unitScale,
							Detail: fmt.Sprintf("报价表“%s”行算术错误：单价 %.2f × 数量 %.4g 应为 %.2f，表内实填 %.2f（差额 %+.2f）",
								truncateRunes(label, 24), up, qty, expected, actual, diff),
						})
					}
					rowSum += actual * unitScale
					rowSumCount++
					continue
				}
			}
			// 仅存在合价列时也累加供汇总验算
			if cols.totalCol >= 0 {
				if val, ok := extractRowAmount(row, cols.totalCol, unitScale); ok && val > 0 {
					rowSum += val
					rowSumCount++
				}
			}
		}

		// 校验汇总总计
		if grandTotal > 0 {
			compareSum := rowSum
			sumLabel := fmt.Sprintf("%d项分项之和", rowSumCount)
			if subtotalSeen && len(subtotals) >= 2 {
				subSum := 0.0
				for _, s := range subtotals {
					subSum += s
				}
				// 若分节小计之和更接近总计，或无普通行直接累小计
				if rowSumCount == 0 || math.Abs(subSum-grandTotal) < math.Abs(rowSum-grandTotal) {
					compareSum = subSum
					sumLabel = fmt.Sprintf("%d个小计之和", len(subtotals))
				}
			}
			if compareSum > 0 {
				diff := round2(grandTotal - compareSum)
				if math.Abs(diff) > 0.02 {
					report.Issues = append(report.Issues, arithmeticIssue{
						Kind: "sum_mismatch", FileID: blk.FileID, FileName: fname, PageNo: blk.PageNo,
						Quote:    truncateRunes(grandTotalRow, 180),
						Expected: round2(compareSum), Actual: round2(grandTotal), Diff: diff,
						Detail: fmt.Sprintf("报价表汇总算术错误：%s为 %.2f 元，表内合计实填 %.2f 元（差额 %+.2f 元）",
							sumLabel, compareSum, grandTotal, diff),
					})
				}
			}
		}
	}

	// 2. 全书文本层扫描：中文大写金额 ↔ 小写数值精确比对 & 总价摘录
	for _, p := range pages {
		text := strings.TrimSpace(p.Content)
		if text == "" {
			continue
		}
		if !containsAny(text, []string{"大写", "投标总价", "投标报价", "开标一览表", "报价汇总", "人民币"}) {
			continue
		}
		fname := fileNameOf(p.FileID)
		lines := strings.Split(text, "\n")
		for idx, line := range lines {
			// 组合相邻两行作为窗口，覆盖“大写：...\n小写：...”排版
			window := strings.TrimSpace(line)
			if idx+1 < len(lines) {
				window = window + " " + strings.TrimSpace(lines[idx+1])
			}
			if !strings.Contains(window, "大写") {
				continue
			}
			cm := chineseAmountPairRe.FindStringSubmatch(window)
			lm := lowercaseAmountRe.FindStringSubmatch(window)
			if len(cm) < 2 || len(lm) < 2 {
				continue
			}
			cnVal, okCN := parseChineseCurrency(cm[1])
			numStr := strings.ReplaceAll(lm[1], ",", "")
			lowVal, errLow := strconv.ParseFloat(numStr, 64)
			if !okCN || errLow != nil || cnVal <= 0 || lowVal <= 0 {
				continue
			}
			if len(lm) >= 3 && lm[2] == "万元" {
				lowVal *= 10000
			}
			report.DetectedTotals = append(report.DetectedTotals, lowVal)
			diff := round2(lowVal - cnVal)
			if math.Abs(diff) > 0.015 {
				report.Issues = append(report.Issues, arithmeticIssue{
					Kind: "chinese_mismatch", FileID: p.FileID, FileName: fname, PageNo: p.PageNo,
					Quote:    truncateRunes(window, 180),
					Expected: round2(cnVal), Actual: round2(lowVal), Diff: diff,
					Detail: fmt.Sprintf("大小写金额换算不一致：大写“%s”折合 %.2f 元，小写实填 %.2f 元（差额 %+.2f 元）",
						cm[1], cnVal, lowVal, diff),
				})
			}
			report.Facts = append(report.Facts, &model.BidReviewV2FactLedger{
				ProjectID:       projectID,
				FactCategory:    "price",
				FactKey:         "bid_total_price_pair",
				RawValue:        truncateRunes(window, 200),
				NormalizedValue: fmt.Sprintf("小写=%.2f元 / 大写=%.2f元", lowVal, cnVal),
				FileID:          p.FileID,
				FileName:        fname,
				PageNo:          p.PageNo,
				Quote:           truncateRunes(window, 180),
				SectionHint:     "大小写报价核对",
				SourceEngine:    "rule",
			})
		}
	}

	// 3. 最高限价校验
	if report.HasCeiling && len(report.DetectedTotals) > 0 {
		maxBid := 0.0
		for _, v := range report.DetectedTotals {
			if v > maxBid {
				maxBid = v
			}
		}
		if maxBid > report.CeilingAmount+0.01 {
			// 找到对应最大报价所在事实作为证据
			var evFileID int64
			var evFileName, evQuote string
			var evPage int32
			for _, f := range report.Facts {
				if strings.Contains(f.NormalizedValue, fmt.Sprintf("%.2f", maxBid)) {
					evFileID, evFileName, evPage, evQuote = f.FileID, f.FileName, f.PageNo, f.Quote
					break
				}
			}
			report.Issues = append(report.Issues, arithmeticIssue{
				Kind: "exceed_ceiling", FileID: evFileID, FileName: evFileName, PageNo: evPage,
				Quote:    firstNonEmpty(evQuote, fmt.Sprintf("识别投标总价 %.2f 元", maxBid)),
				Expected: report.CeilingAmount, Actual: maxBid, Diff: round2(maxBid - report.CeilingAmount),
				Detail: fmt.Sprintf("投标报价超招标最高限价：识别总报价 %.2f 元，超过最高限价 %.2f 元（超出 %.2f 元）",
					maxBid, report.CeilingAmount, maxBid-report.CeilingAmount),
			})
		}
	}

	// 去重并构造最终判定结论与证据
	evidences := make([]*model.BidReviewV2Evidence, 0, min(10, len(report.Issues)))
	details := make([]string, 0, 5)
	seenIssue := map[string]bool{}
	dedupIssues := make([]arithmeticIssue, 0, len(report.Issues))
	for _, iss := range report.Issues {
		key := fmt.Sprintf("%s:%d:%s", iss.Kind, iss.PageNo, iss.Detail)
		if seenIssue[key] {
			continue
		}
		seenIssue[key] = true
		dedupIssues = append(dedupIssues, iss)
		if len(details) < 5 {
			details = append(details, fmt.Sprintf("P%d %s", iss.PageNo, iss.Detail))
		}
		if len(evidences) < 10 && iss.PageNo > 0 {
			evidences = append(evidences, &model.BidReviewV2Evidence{
				ProjectID: projectID, Side: "bid", FileID: iss.FileID, FileName: iss.FileName,
				PageNo: iss.PageNo, Quote: truncateRunes(iss.Quote, 200), MatchScore: 3,
			})
		}
	}
	report.Issues = dedupIssues

	if len(report.Issues) > 0 {
		return verdictResult{
			Status: FindingError, Severity: "high",
			Reason:     fmt.Sprintf("确定性算术引擎检出 %d 处报价算术/大小写/限价异常：%s。", len(report.Issues), strings.Join(details, "；")),
			Suggestion: "逐项核对分项报价表公式（单价×数量=合价、分项之和=总计）、修正大小写换算并确保最终报价不超招标最高限价。",
			Confidence: "high",
			Engine:     "rule",
		}, evidences, report
	}

	if report.CheckedTables == 0 && len(report.DetectedTotals) == 0 {
		return verdictResult{
			Status: FindingWarning, Severity: "medium",
			Reason:     "未在投标文件文本/表格层识别到标准结构化分项报价表或大小写报价对（可能为纯图片扫描报价表或单独封装报价文件），无法自动完成算术验算。",
			Suggestion: "请人工复核开标一览表与分项报价表的单价×数量、分项合计、大小写金额与最高限价。",
			Confidence: "low",
			Engine:     "rule",
		}, nil, report
	}

	ceilingNote := ""
	if report.HasCeiling {
		ceilingNote = fmt.Sprintf("，未超过招标最高限价 %.2f 元", report.CeilingAmount)
	}
	passEvs := make([]*model.BidReviewV2Evidence, 0, 3)
	for _, f := range report.Facts {
		if f.PageNo > 0 && len(passEvs) < 3 {
			passEvs = append(passEvs, &model.BidReviewV2Evidence{
				ProjectID: projectID, Side: "bid", FileID: f.FileID, FileName: f.FileName,
				PageNo: f.PageNo, Quote: truncateRunes(f.Quote, 200), MatchScore: 2,
			})
		}
	}
	return verdictResult{
		Status: FindingPass, Severity: "low",
		Reason:     fmt.Sprintf("确定性算术引擎已复核 %d 张报价表（%d 行明细）及全书大小写报价对，单价×数量、分项合计与大小写换算均一致%s。", report.CheckedTables, report.CheckedRows, ceilingNote),
		Suggestion: "无需整改。",
		Confidence: "high",
		Engine:     "rule",
	}, passEvs, report
}

type priceTableCols struct {
	nameCol      int
	qtyCol       int
	unitPriceCol int
	totalCol     int
	unitScale    float64 // 1.0=元，10000.0=万元
}

func (c priceTableCols) isPriceTable() bool {
	return c.totalCol >= 0 || (c.unitPriceCol >= 0 && c.qtyCol >= 0)
}

func detectPriceTableColumns(headers []string) priceTableCols {
	cols := priceTableCols{nameCol: -1, qtyCol: -1, unitPriceCol: -1, totalCol: -1, unitScale: 1.0}
	joined := strings.Join(headers, " ")
	if strings.Contains(joined, "万元") {
		cols.unitScale = 10000.0
	}
	for idx, raw := range headers {
		h := strings.ReplaceAll(strings.TrimSpace(raw), " ", "")
		if h == "" {
			continue
		}
		if cols.nameCol < 0 && containsAny(h, []string{"名称", "品目", "项目", "货物", "服务", "分项"}) && !strings.Contains(h, "编号") {
			cols.nameCol = idx
		}
		if cols.qtyCol < 0 && containsAny(h, []string{"数量", "工程量"}) {
			cols.qtyCol = idx
		}
		if cols.unitPriceCol < 0 && containsAny(h, []string{"单价"}) && !containsAny(h, []string{"限价"}) {
			cols.unitPriceCol = idx
		}
		if containsAny(h, []string{"合价", "小计", "总价", "金额", "报价"}) && !containsAny(h, []string{"单价", "限价", "大写", "备注", "税率"}) {
			cols.totalCol = idx
		}
	}
	return cols
}

func cellAt(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

func isGrandTotalRow(text string) bool {
	compact := strings.ReplaceAll(strings.ReplaceAll(text, " ", ""), "\u3000", "")
	return containsAny(compact, []string{"投标总价", "投标总报价", "总报价", "总合计", "总计", "合计"}) && !strings.Contains(compact, "小计")
}

func isSubTotalRow(text string) bool {
	compact := strings.ReplaceAll(strings.ReplaceAll(text, " ", ""), "\u3000", "")
	return strings.Contains(compact, "小计") || strings.Contains(compact, "分项合计")
}

func extractRowAmount(row []string, preferredCol int, unitScale float64) (float64, bool) {
	if preferredCol >= 0 {
		if v, ok := parsePureNumber(cellAt(row, preferredCol)); ok && v > 0 {
			return v * unitScale, true
		}
	}
	// 兜底：从右往左寻找合法金额列
	for i := len(row) - 1; i >= 0; i-- {
		if v, ok := parsePureNumber(row[i]); ok && v > 0 {
			return v * unitScale, true
		}
	}
	return 0, false
}

func parsePureNumber(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	s = strings.NewReplacer("￥", "", "¥", "", "RMB", "", "人民币", "", "元", "", " ", "", "\u3000", "").Replace(s)
	m := numTokenRe.FindString(s)
	if m == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(m, ",", ""), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// parseAmountYuan 解析招标限价/预算文本（支持“500万元”“5,000,000.00元”等格式）为元。
func parseAmountYuan(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	m := numTokenRe.FindString(s)
	if m == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(m, ",", ""), 64)
	if err != nil || v <= 0 {
		return 0, false
	}
	if strings.Contains(s, "亿元") || strings.Contains(s, "亿") {
		return v * 1e8, true
	}
	if strings.Contains(s, "万元") || strings.Contains(s, "万") {
		return v * 1e4, true
	}
	return v, true
}

// parseChineseCurrency 将中文大写金额解析为精确数值（元），支持亿/万/仟/佰/拾/元/角/分。
func parseChineseCurrency(raw string) (float64, bool) {
	s := strings.NewReplacer("人民币", "", "整", "", "正", "", " ", "", "\u3000", "").Replace(strings.TrimSpace(raw))
	if s == "" {
		return 0, false
	}
	digits := map[rune]int64{
		'零': 0, '〇': 0,
		'壹': 1, '一': 1,
		'贰': 2, '貳': 2, '二': 2, '两': 2,
		'叁': 3, '參': 3, '三': 3,
		'肆': 4, '四': 4,
		'伍': 5, '五': 5,
		'陆': 6, '陸': 6, '六': 6,
		'柒': 7, '七': 7,
		'捌': 8, '八': 8,
		'玖': 9, '九': 9,
	}
	smallUnits := map[rune]int64{
		'拾': 10, '十': 10,
		'佰': 100, '百': 100,
		'仟': 1000, '千': 1000,
	}

	var totalYuan int64
	var section int64
	var currentNum int64 = -1
	var jiao, fen int64
	hasValidToken := false

	for _, r := range s {
		if d, ok := digits[r]; ok {
			currentNum = d
			hasValidToken = true
			continue
		}
		if u, ok := smallUnits[r]; ok {
			hasValidToken = true
			if currentNum < 0 {
				currentNum = 1
			}
			section += currentNum * u
			currentNum = -1
			continue
		}
		switch r {
		case '万', '萬':
			hasValidToken = true
			if currentNum > 0 {
				section += currentNum
				currentNum = -1
			}
			if section == 0 {
				section = 1
			}
			totalYuan += section * 10000
			section = 0
		case '亿', '億':
			hasValidToken = true
			if currentNum > 0 {
				section += currentNum
				currentNum = -1
			}
			if section == 0 {
				section = 1
			}
			totalYuan = (totalYuan + section) * 100000000
			section = 0
		case '元', '圆', '圓':
			hasValidToken = true
			if currentNum > 0 {
				section += currentNum
				currentNum = -1
			}
			totalYuan += section
			section = 0
		case '角':
			hasValidToken = true
			if currentNum >= 0 {
				jiao = currentNum
				currentNum = -1
			}
		case '分':
			hasValidToken = true
			if currentNum >= 0 {
				fen = currentNum
				currentNum = -1
			}
		}
	}
	if !hasValidToken {
		return 0, false
	}
	if currentNum > 0 {
		section += currentNum
	}
	totalYuan += section
	val := float64(totalYuan) + float64(jiao)*0.1 + float64(fen)*0.01
	return round2(val), val > 0
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func snapshotBaselineValue(snap *analysisSnapshot, key string) string {
	if snap == nil {
		return ""
	}
	if snap.Baseline != nil {
		if entry, ok := snap.Baseline[key]; ok && strings.TrimSpace(entry.Value) != "" {
			return strings.TrimSpace(entry.Value)
		}
	}
	for _, f := range snap.Fields {
		if f.Key == key && strings.TrimSpace(f.Value) != "" {
			return strings.TrimSpace(f.Value)
		}
	}
	return ""
}
