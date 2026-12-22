package internalagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"bid-engine/pkg/handler"
	"bid-engine/pkg/middleware"
	bidreviewRepo "bid-engine/pkg/repo/bidreview"
)

type tenderSnapshotView struct {
	ScoringRows []struct {
		Page     int    `json:"page"`
		Item     string `json:"item"`
		Score    string `json:"score"`
		Criteria string `json:"criteria"`
		Response string `json:"response"`
		Quote    string `json:"quote"`
	} `json:"scoring_rows"`
	Clauses []struct {
		Title      string `json:"title"`
		Content    string `json:"content"`
		Importance string `json:"importance"`
		Page       int    `json:"page"`
		Quote      string `json:"quote"`
	} `json:"clauses"`
}

// GetReviewTenderClause 供 bid-agent 的 read_tender_clause 工具回调，拉取未截断的完整招标条款与对应原页。
//
// 路由：GET /internal/agent/review/tender-clause?project_id=1&item_id=2
func (s *svcImpl) GetReviewTenderClause(c *gin.Context) {
	projectID, err := strconv.ParseInt(strings.TrimSpace(c.Query("project_id")), 10, 64)
	if err != nil || projectID <= 0 {
		c.JSON(400, gin.H{"code": 400, "msg": "project_id 参数无效"})
		return
	}
	itemID, err := strconv.ParseInt(strings.TrimSpace(c.Query("item_id")), 10, 64)
	if err != nil || itemID <= 0 {
		c.JSON(400, gin.H{"code": 400, "msg": "item_id 参数无效"})
		return
	}

	ctx := c.Request.Context()
	userID := middleware.GetInternalAgentUserID(c)
	repo := bidreviewRepo.GetInstance()

	// 严格校验项目归属（防止跨租户越权回调）
	proj, err := repo.GetProjectForUser(ctx, userID, projectID)
	if err != nil || proj == nil {
		c.JSON(404, gin.H{"code": 404, "msg": "审核项目不存在"})
		return
	}

	item, err := repo.GetChecklistItemByID(ctx, itemID)
	if err != nil || item == nil || item.ProjectID != projectID {
		c.JSON(404, gin.H{"code": 404, "msg": "审核清单项不存在"})
		return
	}

	var origin struct {
		FileID int64 `json:"file_id"`
	}
	_ = json.Unmarshal([]byte(item.OriginJSON), &origin)

	// 定位对应的招标文件与完整页正文（不截断）
	tenderFiles, _ := repo.GetFilesByProjectAndType(ctx, projectID, "tender")
	var targetFileID int64
	var targetFileName string
	for _, f := range tenderFiles {
		if origin.FileID > 0 && f.ID == origin.FileID {
			targetFileID = f.ID
			targetFileName = f.FileName
			break
		}
	}
	if targetFileID == 0 && len(tenderFiles) > 0 {
		targetFileID = tenderFiles[0].ID
		targetFileName = tenderFiles[0].FileName
	}

	fullPageContent := ""
	if targetFileID > 0 && item.TenderPage > 0 {
		pages, pErr := repo.GetPagesByFileRange(ctx, targetFileID, item.TenderPage, item.TenderPage)
		if pErr == nil && len(pages) > 0 {
			fullPageContent = strings.TrimSpace(pages[0].Content)
		}
	}

	matchedClauses := extractSnapshotClauses(ctx, repo, projectID, item.Title, item.TenderPage)

	handler.SendOKResp(c, map[string]any{
		"project_id":        projectID,
		"item_id":           item.ID,
		"title":             item.Title,
		"dimension":         item.Dimension,
		"category":          item.Category,
		"requirement":       item.Requirement,
		"expected_evidence": item.ExpectedEvidence,
		"severity":          item.Severity,
		"tender_page":       item.TenderPage,
		"tender_quote":      item.TenderQuote,
		"tender_file_id":    targetFileID,
		"tender_file_name":  targetFileName,
		"full_page_content": fullPageContent,
		"matched_clauses":   matchedClauses,
	})
}

// GetReviewFactLedger 供 bid-agent 的 query_fact_ledger 工具回调，按项目与分类查询全书事实账本。
//
// 路由：GET /internal/agent/review/fact-ledger?project_id=1&fact_category=schedule&fact_key=delivery_period&limit=60
func (s *svcImpl) GetReviewFactLedger(c *gin.Context) {
	projectID, err := strconv.ParseInt(strings.TrimSpace(c.Query("project_id")), 10, 64)
	if err != nil || projectID <= 0 {
		c.JSON(400, gin.H{"code": 400, "msg": "project_id 参数无效"})
		return
	}
	limit := 60
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if v, pErr := strconv.Atoi(raw); pErr == nil && v > 0 && v <= 200 {
			limit = v
		}
	}
	ctx := c.Request.Context()
	userID := middleware.GetInternalAgentUserID(c)
	repo := bidreviewRepo.GetInstance()

	proj, err := repo.GetProjectForUser(ctx, userID, projectID)
	if err != nil || proj == nil {
		c.JSON(404, gin.H{"code": 404, "msg": "审核项目不存在"})
		return
	}
	rows, err := repo.ListFactLedger(ctx, projectID, c.Query("fact_category"), c.Query("fact_key"), limit)
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "msg": "查询事实账本失败"})
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		items = append(items, map[string]any{
			"id":               r.ID,
			"fact_category":    r.FactCategory,
			"fact_key":         r.FactKey,
			"raw_value":        r.RawValue,
			"normalized_value": r.NormalizedValue,
			"file_id":          r.FileID,
			"file_name":        r.FileName,
			"page_no":          r.PageNo,
			"quote":            r.Quote,
			"section_hint":     r.SectionHint,
			"source_engine":    r.SourceEngine,
		})
	}
	handler.SendOKResp(c, map[string]any{
		"project_id": projectID,
		"total":      len(items),
		"items":      items,
	})
}

func extractSnapshotClauses(
	ctx context.Context,
	repo bidreviewRepo.Service,
	projectID int64,
	itemTitle string,
	tenderPage int32,
) []string {
	snapRow, err := repo.GetSnapshot(ctx, projectID)
	if err != nil || snapRow == nil || strings.TrimSpace(snapRow.SnapshotJSON) == "" {
		return nil
	}
	var snap tenderSnapshotView
	if err := json.Unmarshal([]byte(snapRow.SnapshotJSON), &snap); err != nil {
		return nil
	}

	titleKey := strings.TrimSpace(itemTitle)
	out := make([]string, 0, 5)
	for _, cl := range snap.Clauses {
		if len(out) >= 5 {
			break
		}
		matchPage := tenderPage > 0 && int32(cl.Page) == tenderPage
		matchTitle := titleKey != "" && (strings.Contains(cl.Title, titleKey) || strings.Contains(titleKey, cl.Title))
		if matchPage || matchTitle {
			out = append(out, fmt.Sprintf("[条款 P%d] %s：%s", cl.Page, cl.Title, cl.Content))
		}
	}
	for _, sr := range snap.ScoringRows {
		if len(out) >= 5 {
			break
		}
		matchPage := tenderPage > 0 && int32(sr.Page) == tenderPage
		matchTitle := titleKey != "" && (strings.Contains(sr.Item, titleKey) || strings.Contains(titleKey, sr.Item))
		if matchPage || matchTitle {
			out = append(out, fmt.Sprintf("[评分项 P%d 分值:%s] %s | 评分标准：%s | 响应要求：%s", sr.Page, sr.Score, sr.Item, sr.Criteria, sr.Response))
		}
	}
	return out
}
