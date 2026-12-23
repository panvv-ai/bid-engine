package bidgen

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/entity"
	"bid-engine/pkg/repo/agentclient"
)

// PreDeliveryCheckResp 交付前全篇确定性体检报告（零 LLM 延迟，秒级反馈）
type PreDeliveryCheckResp struct {
	Passed       bool                             `json:"passed"`
	Summary      PreDeliveryCheckSummary          `json:"summary"`
	Placeholders []PreDeliveryPlaceholderItem     `json:"placeholders"`
	BlindBidHits []PreDeliveryBlindBidHit         `json:"blindBidHits"`
	Consistencies []PreDeliveryConsistencyWarning `json:"consistencies"`
	ScoringAudit PreDeliveryScoringAudit          `json:"scoringAudit"`
}

type PreDeliveryCheckSummary struct {
	PlaceholderCount   int `json:"placeholderCount"`
	BlindBidHitCount   int `json:"blindBidHitCount"`
	ConsistencyCount   int `json:"consistencyCount"`
	ScoringTotal       int `json:"scoringTotal"`
	ScoringCovered     int `json:"scoringCovered"`
	ScoringPartial     int `json:"scoringPartial"`
	ScoringUncovered   int `json:"scoringUncovered"`
	BlockingIssueCount int `json:"blockingIssueCount"`
}

type PreDeliveryPlaceholderItem struct {
	PlaceholderID string `json:"placeholderId"`
	OutlineID     int64  `json:"outlineId"`
	ChapterTitle  string `json:"chapterTitle"`
	Name          string `json:"name"`
	Reason        string `json:"reason"`
	Mandatory     bool   `json:"mandatory"`
}

type PreDeliveryBlindBidHit struct {
	Term         string `json:"term"`
	Location     string `json:"location"` // cover / body
	OutlineID    int64  `json:"outlineId"`
	ChapterTitle string `json:"chapterTitle"`
	Snippet      string `json:"snippet"`
}

type PreDeliveryConsistencyClaim struct {
	OutlineID    int64  `json:"outlineId"`
	ChapterTitle string `json:"chapterTitle"`
	ValueText    string `json:"valueText"`
	Snippet      string `json:"snippet"`
}

type PreDeliveryConsistencyWarning struct {
	Category string                        `json:"category"` // delivery_period / warranty / response_time
	Label    string                        `json:"label"`
	Message  string                        `json:"message"`
	Claims   []PreDeliveryConsistencyClaim `json:"claims"`
}

type PreDeliveryScoringAudit struct {
	Total     int                         `json:"total"`
	Covered   int                         `json:"covered"`
	Partial   int                         `json:"partial"`
	Unwritten int                         `json:"unwritten"`
	Unbound   int                         `json:"unbound"`
	Items     []PreDeliveryScoringRowItem `json:"items"`
}

type PreDeliveryScoringRowItem struct {
	ScoreID      string `json:"scoreId"`
	Item         string `json:"item"`
	Score        string `json:"score"`
	Status       string `json:"status"` // covered / partial / unwritten / unbound
	OutlineID    int64  `json:"outlineId"`
	ChapterTitle string `json:"chapterTitle"`
}

type docChapterSection struct {
	OutlineID int64
	Title     string
	Text      strings.Builder
}

var (
	reDeliveryDays   = regexp.MustCompile(`(?:总?工期|交付(?:期|周期)|项目(?:实施|建设)周期|交货期)[^。；\n]{0,16}?(\d+(?:\.\d+)?)\s*(个?(?:自然日|工作日|日历天|天)|个?月)`)
	reWarrantyPeriod = regexp.MustCompile(`(?:质保期?|免费(?:质保|维保|维护)期?|缺陷责任期)[^。；\n]{0,16}?(\d+(?:\.\d+)?)\s*(年|个?月)`)
	reResponseHours  = regexp.MustCompile(`(?:(?:应急|故障|现场|到场|售后)?响应时间|到场时间)[^。；\n]{0,14}?(?:不超过|不大于|以内|内)?\s*(\d+(?:\.\d+)?)\s*(小时|分钟)`)
)

// PreDeliveryCheck 标书交付前全篇确定性体检
// POST /zb/file-gen/project/pre-delivery-check
func (s *svcImpl) PreDeliveryCheck(c *gin.Context) {
	var req entity.BidGenPreDeliveryCheckReq
	if err := c.ShouldBindJSON(&req); err != nil || req.ProjectID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "projectId 不能为空"})
		return
	}
	userID := entity.GetUserIDFromCtx(c)
	proj, err := s.repo.GetProjectForUser(c, userID, req.ProjectID)
	if err != nil || proj == nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "项目不存在"})
		return
	}

	ctx := c.Request.Context()
	docContent, _ := s.repo.GetDocContent(c, proj.ID)
	outlineNodes, _ := s.repo.GetOutlineByProjectID(c, proj.ID)
	specByOutlineID := s.loadOutlineSpecMap(ctx, proj.ID)

	nodeByID := make(map[int64]*model.BidGenOutline, len(outlineNodes))
	for _, n := range outlineNodes {
		nodeByID[n.ID] = n
	}

	// 解析 live doc_json，一次遍历同时提取：占位符列表 + 分章节正文文本
	placeholders := make([]PreDeliveryPlaceholderItem, 0)
	sections := make([]*docChapterSection, 0)
	if docContent != nil && strings.TrimSpace(docContent.DocJSON) != "" {
		var doc pmNode
		if json.Unmarshal([]byte(docContent.DocJSON), &doc) == nil {
			var cur *docChapterSection
			var walk func(nodes []pmNode)
			walk = func(nodes []pmNode) {
				for _, node := range nodes {
					if node.Type == "heading" {
						oid, _ := outlineIDFromAttrs(node.Attrs)
						title := strings.TrimSpace(collectPMNodeText(node))
						if oid > 0 {
							if n := nodeByID[oid]; n != nil && title == "" {
								title = n.Title
							}
						}
						cur = &docChapterSection{OutlineID: oid, Title: title}
						sections = append(sections, cur)
						continue
					}
					if node.Type == "materialPlaceholder" {
						pid := attrString(node.Attrs, "placeholderId")
						name := attrString(node.Attrs, "name")
						reason := attrString(node.Attrs, "reason")
						mandatory := attrBool(node.Attrs, "mandatory")
						oid := int64(0)
						chTitle := "未归属章节"
						if cur != nil {
							oid = cur.OutlineID
							if cur.Title != "" {
								chTitle = cur.Title
							}
						}
						placeholders = append(placeholders, PreDeliveryPlaceholderItem{
							PlaceholderID: pid,
							OutlineID:     oid,
							ChapterTitle:  chTitle,
							Name:          name,
							Reason:        reason,
							Mandatory:     mandatory,
						})
						continue
					}
					if node.Type == "text" && node.Text != "" {
						if cur == nil {
							cur = &docChapterSection{OutlineID: 0, Title: "文档开头"}
							sections = append(sections, cur)
						}
						cur.Text.WriteString(node.Text)
						continue
					}
					if len(node.Content) > 0 {
						walk(node.Content)
						if cur != nil && (node.Type == "paragraph" || node.Type == "tableRow" || node.Type == "listItem") {
							cur.Text.WriteString("\n")
						}
					}
				}
			}
			walk(doc.Content)
		}
	}

	// 2. 暗标违禁词全篇扫描（仅当开启暗标或用户显式传入违禁词时执行）
	blindHits := make([]PreDeliveryBlindBidHit, 0)
	explicitAnon := req.IsAnonymous
	isAnon, forbiddenTerms := s.resolveAnonymousAndForbiddenTerms(ctx, proj, &explicitAnon, req.ForbiddenTerms)
	if !isAnon && len(req.ForbiddenTerms) > 0 {
		for _, t := range req.ForbiddenTerms {
			trimmed := strings.TrimSpace(t)
			if len([]rune(trimmed)) >= 2 {
				forbiddenTerms = append(forbiddenTerms, trimmed)
			}
		}
	}
	if len(forbiddenTerms) > 0 {
		// 先检查封面投标人字段
		coverBidder := strings.TrimSpace(req.CoverBidder)
		if coverBidder != "" {
			lowerBidder := strings.ToLower(coverBidder)
			for _, term := range forbiddenTerms {
				if strings.Contains(lowerBidder, strings.ToLower(term)) {
					blindHits = append(blindHits, PreDeliveryBlindBidHit{
						Term:         term,
						Location:     "cover",
						OutlineID:    0,
						ChapterTitle: "封面信息（投标人名称）",
						Snippet:      truncateRunes(coverBidder, 80),
					})
					break
				}
			}
		}
		// 扫描所有正文与表格文本（每章每词最多记录一次，避免刷屏）
		const maxBlindHits = 40
		for _, sec := range sections {
			if len(blindHits) >= maxBlindHits {
				break
			}
			body := sec.Text.String()
			if strings.TrimSpace(body) == "" {
				continue
			}
			lowerBody := strings.ToLower(body)
			for _, term := range forbiddenTerms {
				if len(blindHits) >= maxBlindHits {
					break
				}
				idx := strings.Index(lowerBody, strings.ToLower(term))
				if idx < 0 {
					continue
				}
				blindHits = append(blindHits, PreDeliveryBlindBidHit{
					Term:         term,
					Location:     "body",
					OutlineID:    sec.OutlineID,
					ChapterTitle: firstNonEmptyString(sec.Title, "正文"),
					Snippet:      extractSnippetAround(body, idx, len(term), 24),
				})
			}
		}
	}

	// 3. 跨章核心承诺一致性核对（工期、质保期、应急响应时间）
	consistencies := auditCrossChapterCommitments(sections)

	// 4. 评分标准覆盖审计（融合蓝图绑定 + 章节写作状态 + 语义审校结果）
	scoringAudit := s.auditScoringCoverage(ctx, proj, outlineNodes, specByOutlineID)

	blockingCount := len(placeholders) + len(blindHits) + len(consistencies) + scoringAudit.Unwritten + scoringAudit.Unbound
	resp := PreDeliveryCheckResp{
		Passed: blockingCount == 0,
		Summary: PreDeliveryCheckSummary{
			PlaceholderCount:   len(placeholders),
			BlindBidHitCount:   len(blindHits),
			ConsistencyCount:   len(consistencies),
			ScoringTotal:       scoringAudit.Total,
			ScoringCovered:     scoringAudit.Covered,
			ScoringPartial:     scoringAudit.Partial,
			ScoringUncovered:   scoringAudit.Unwritten + scoringAudit.Unbound,
			BlockingIssueCount: blockingCount,
		},
		Placeholders:  placeholders,
		BlindBidHits:  blindHits,
		Consistencies: consistencies,
		ScoringAudit:  scoringAudit,
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": resp})
}

func (s *svcImpl) auditScoringCoverage(
	ctx context.Context,
	proj *model.BidGenProject,
	outlineNodes []*model.BidGenOutline,
	specByOutlineID map[int64]*model.BidGenOutlineSpec,
) PreDeliveryScoringAudit {
	rows := s.loadScoringRows(ctx, proj)
	audit := PreDeliveryScoringAudit{
		Total: len(rows),
		Items: make([]PreDeliveryScoringRowItem, 0, len(rows)),
	}
	if len(rows) == 0 {
		return audit
	}

	nodeByID := make(map[int64]*model.BidGenOutline, len(outlineNodes))
	for _, n := range outlineNodes {
		nodeByID[n.ID] = n
	}

	// 1. 建立 scoreID -> 蓝图绑定节点列表
	boundOutlineByScore := make(map[string]*model.BidGenOutline)
	for outlineID, sp := range specByOutlineID {
		if sp == nil || strings.TrimSpace(sp.ScoringRefsJSON) == "" {
			continue
		}
		var refs []agentclient.BlueprintScoringRef
		if json.Unmarshal([]byte(sp.ScoringRefsJSON), &refs) != nil {
			continue
		}
		node := nodeByID[outlineID]
		if node == nil {
			continue
		}
		for _, r := range refs {
			sid := strings.TrimSpace(r.ScoreID)
			if sid == "" {
				continue
			}
			// 优先保留已完成的章节作为主响应章节
			if existing := boundOutlineByScore[sid]; existing == nil || existing.GenStatus != OutlineGenSucceeded {
				boundOutlineByScore[sid] = node
			}
		}
	}

	// 2. 加载章节最新写作语义审校覆盖结果（bid_gen_chapter_spec.coverage_json）
	semanticStatusByScore := make(map[string]string)
	if s.repo != nil && s.repo.DB() != nil {
		var chapterSpecs []*model.BidGenChapterSpec
		if err := s.repo.DB().WithContext(ctx).
			Where("project_id = ?", proj.ID).
			Order("id ASC").
			Find(&chapterSpecs).Error; err == nil {
			for _, cs := range chapterSpecs {
				if strings.TrimSpace(cs.CoverageJSON) == "" {
					continue
				}
				var cov []struct {
					Ref    string `json:"ref"`
					Status string `json:"status"`
				}
				if json.Unmarshal([]byte(cs.CoverageJSON), &cov) == nil {
					for _, item := range cov {
						ref := strings.TrimSpace(item.Ref)
						if ref == "" {
							continue
						}
						st := strings.ToLower(strings.TrimSpace(item.Status))
						if st == "covered" || (st == "partial" && semanticStatusByScore[ref] != "covered") {
							semanticStatusByScore[ref] = st
						}
					}
				}
			}
		}
	}

	for _, r := range rows {
		sid := strings.TrimSpace(r.Ref)
		node := boundOutlineByScore[sid]
		sem := semanticStatusByScore[sid]
		status := "unbound"
		var oid int64
		var chTitle string
		if node != nil {
			oid = node.ID
			chTitle = node.Title
			if node.GenStatus == OutlineGenSucceeded {
				if sem == "partial" {
					status = "partial"
				} else {
					status = "covered"
				}
			} else {
				status = "unwritten"
			}
		} else if sem == "covered" {
			status = "covered"
		} else if sem == "partial" {
			status = "partial"
		}

		switch status {
		case "covered":
			audit.Covered++
		case "partial":
			audit.Partial++
		case "unwritten":
			audit.Unwritten++
		default:
			audit.Unbound++
		}
		audit.Items = append(audit.Items, PreDeliveryScoringRowItem{
			ScoreID:      sid,
			Item:         r.Item,
			Score:        r.Score,
			Status:       status,
			OutlineID:    oid,
			ChapterTitle: chTitle,
		})
	}
	return audit
}

type normalizedClaim struct {
	OutlineID    int64
	ChapterTitle string
	NormValue    float64
	DisplayValue string
	Snippet      string
}

func auditCrossChapterCommitments(sections []*docChapterSection) []PreDeliveryConsistencyWarning {
	warnings := make([]PreDeliveryConsistencyWarning, 0)
	checkCategory := func(category, label string, re *regexp.Regexp, normalize func(val float64, unit string) (float64, string)) {
		var claims []normalizedClaim
		distinctVals := make(map[string]bool)
		for _, sec := range sections {
			text := sec.Text.String()
			if strings.TrimSpace(text) == "" {
				continue
			}
			m := re.FindStringSubmatchIndex(text)
			if len(m) < 6 {
				continue
			}
			numStr := text[m[2]:m[3]]
			unitStr := text[m[4]:m[5]]
			val, err := strconv.ParseFloat(numStr, 64)
			if err != nil || val <= 0 {
				continue
			}
			normVal, disp := normalize(val, unitStr)
			key := fmt.Sprintf("%.2f", normVal)
			distinctVals[key] = true
			claims = append(claims, normalizedClaim{
				OutlineID:    sec.OutlineID,
				ChapterTitle: firstNonEmptyString(sec.Title, "正文"),
				NormValue:    normVal,
				DisplayValue: disp,
				Snippet:      extractSnippetAround(text, m[0], m[1]-m[0], 18),
			})
		}
		if len(distinctVals) >= 2 && len(claims) >= 2 {
			outClaims := make([]PreDeliveryConsistencyClaim, 0, len(claims))
			seenKey := make(map[string]bool)
			for _, cl := range claims {
				dedup := fmt.Sprintf("%d:%s", cl.OutlineID, cl.DisplayValue)
				if seenKey[dedup] {
					continue
				}
				seenKey[dedup] = true
				outClaims = append(outClaims, PreDeliveryConsistencyClaim{
					OutlineID:    cl.OutlineID,
					ChapterTitle: cl.ChapterTitle,
					ValueText:    cl.DisplayValue,
					Snippet:      cl.Snippet,
				})
				if len(outClaims) >= 6 {
					break
				}
			}
			if len(outClaims) >= 2 {
				warnings = append(warnings, PreDeliveryConsistencyWarning{
					Category: category,
					Label:    label,
					Message:  fmt.Sprintf("检测到多个章节关于“%s”的表述数值不一致，请人工核对统一口径。", label),
					Claims:   outClaims,
				})
			}
		}
	}

	checkCategory("delivery_period", "项目工期 / 交付周期", reDeliveryDays, func(val float64, unit string) (float64, string) {
		if strings.Contains(unit, "月") {
			return val * 30, fmt.Sprintf("%g %s（约 %g 天）", val, unit, val*30)
		}
		return val, fmt.Sprintf("%g %s", val, unit)
	})
	checkCategory("warranty", "免费质保期 / 维保期", reWarrantyPeriod, func(val float64, unit string) (float64, string) {
		if strings.Contains(unit, "年") {
			return val * 12, fmt.Sprintf("%g 年（%g 个月）", val, val*12)
		}
		return val, fmt.Sprintf("%g %s", val, unit)
	})
	checkCategory("response_time", "故障应急响应时间", reResponseHours, func(val float64, unit string) (float64, string) {
		if strings.Contains(unit, "小时") {
			return val * 60, fmt.Sprintf("%g 小时", val)
		}
		return val, fmt.Sprintf("%g 分钟", val)
	})

	return warnings
}

func collectPMNodeText(node pmNode) string {
	if node.Type == "text" {
		return node.Text
	}
	var sb strings.Builder
	for _, ch := range node.Content {
		sb.WriteString(collectPMNodeText(ch))
	}
	return sb.String()
}

func attrString(attrs map[string]interface{}, key string) string {
	if attrs == nil {
		return ""
	}
	if v, ok := attrs[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func attrBool(attrs map[string]interface{}, key string) bool {
	if attrs == nil {
		return false
	}
	if v, ok := attrs[key].(bool); ok {
		return v
	}
	return false
}

func extractSnippetAround(text string, byteIdx, matchByteLen, contextRunes int) string {
	if byteIdx < 0 || byteIdx > len(text) {
		return truncateRunes(strings.TrimSpace(text), 60)
	}
	prefix := []rune(text[:byteIdx])
	endIdx := byteIdx + matchByteLen
	if endIdx > len(text) {
		endIdx = len(text)
	}
	matchPart := text[byteIdx:endIdx]
	suffix := []rune(text[endIdx:])

	start := len(prefix) - contextRunes
	if start < 0 {
		start = 0
	}
	end := contextRunes
	if end > len(suffix) {
		end = len(suffix)
	}
	snippet := string(prefix[start:]) + matchPart + string(suffix[:end])
	snippet = strings.ReplaceAll(snippet, "\n", " ")
	snippet = strings.TrimSpace(snippet)
	if start > 0 {
		snippet = "..." + snippet
	}
	if end < len(suffix) {
		snippet += "..."
	}
	return snippet
}
