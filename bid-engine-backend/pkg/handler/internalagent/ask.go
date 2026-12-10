package internalagent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"bid-engine/lib/common/storage"
	"bid-engine/pkg/db/model"
	"bid-engine/pkg/handler"
	"bid-engine/pkg/handler/bidanalysisv3"
	"bid-engine/pkg/middleware"
)

// GetAskProjectBrief 为 BidAskGraph context_loader 返回轻量级项目/公告概要（不含全文）。
// 路由：GET /internal/agent/ask/project-brief?scope_type=intel|analysis&scope_id=<id>
func (s *svcImpl) GetAskProjectBrief(c *gin.Context) {
	userID := middleware.GetInternalAgentUserID(c)
	scopeType := strings.TrimSpace(c.Query("scope_type"))
	scopeID, err := strconv.ParseInt(strings.TrimSpace(c.Query("scope_id")), 10, 64)
	if err != nil || scopeID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "scope_id 非法"})
		return
	}

	db := storage.GetDB().WithContext(c.Request.Context())
	switch scopeType {
	case "intel":
		var notice model.TenderIntelNotice
		if err := db.Where("id = ?", scopeID).First(&notice).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "招标公告不存在"})
			return
		}
		var attachments []map[string]any
		_ = json.Unmarshal([]byte(strings.TrimSpace(notice.Attachments)), &attachments)
		region := strings.TrimSpace(notice.RegionProvince)
		if city := strings.TrimSpace(notice.RegionCity); city != "" && city != region {
			if region != "" {
				region += " / " + city
			} else {
				region = city
			}
		}
		publishDate := ""
		if notice.PublishDate != nil && !notice.PublishDate.IsZero() {
			publishDate = notice.PublishDate.Format("2006-01-02")
		}
		deadlineAt := ""
		if notice.DeadlineAt != nil && !notice.DeadlineAt.IsZero() {
			deadlineAt = notice.DeadlineAt.Format("2006-01-02 15:04:05")
		}
		handler.SendOKResp(c, gin.H{
			"scope_type":       "intel",
			"scope_id":         notice.ID,
			"title":            notice.Title,
			"publisher":        notice.Publisher,
			"agency":           notice.Agency,
			"project_code":     notice.ProjectCode,
			"budget_text":      notice.BudgetText,
			"budget_amount":    notice.BudgetAmount,
			"region":           region,
			"notice_type":      notice.NoticeType,
			"publish_date":     publishDate,
			"deadline_at":      deadlineAt,
			"url":              notice.URL,
			"attachment_count": len(attachments),
		})
	case "analysis":
		var project model.BidAnalysisV3Project
		if err := db.Where("id = ? AND user_id = ?", scopeID, userID).First(&project).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "招标解析项目不存在或无访问权限"})
			return
		}
		var chapters []*model.BidAnalysisV3Chapter
		_ = db.Where("run_id = ?", project.CurrentRunID).Order("sort_order, id").Limit(60).Find(&chapters).Error
		toc := make([]gin.H, 0, len(chapters))
		for _, ch := range chapters {
			toc = append(toc, gin.H{
				"id":           ch.ID,
				"title":        ch.ChapterTitle,
				"chapter_type": ch.ChapterType,
				"page_start":   ch.PageStart,
				"page_end":     ch.PageEnd,
			})
		}

		var summary model.BidAnalysisV3Summary
		riskCount := 0
		var highlights []string
		if err := db.Where("run_id = ?", project.CurrentRunID).First(&summary).Error; err == nil && strings.TrimSpace(summary.SummaryJSON) != "" {
			var parsed struct {
				Risks      []any    `json:"risks"`
				Highlights []string `json:"highlights"`
			}
			if json.Unmarshal([]byte(summary.SummaryJSON), &parsed) == nil {
				riskCount = len(parsed.Risks)
				if len(parsed.Highlights) > 6 {
					highlights = parsed.Highlights[:6]
				} else {
					highlights = parsed.Highlights
				}
			}
		}

		var tableCount int64
		_ = db.Model(&model.BidAnalysisV3SourceTable{}).Where("run_id = ?", project.CurrentRunID).Count(&tableCount).Error

		var bpGen model.BidAnalysisV3BlueprintGeneration
		bpStatus := "not_generated"
		var associatedBidID int64
		if err := db.Where("project_id = ? AND run_id = ?", project.ID, project.CurrentRunID).Order("id DESC").First(&bpGen).Error; err == nil {
			bpStatus = bpGen.Status
			associatedBidID = bpGen.AssociatedBidProjectID
		}

		handler.SendOKResp(c, gin.H{
			"scope_type":               "analysis",
			"scope_id":                 project.ID,
			"name":                     project.Name,
			"source_file_name":         project.SourceFileName,
			"page_count":               project.PageCount,
			"status":                   project.Status,
			"current_run_id":           project.CurrentRunID,
			"chapters":                 toc,
			"risk_count":               riskCount,
			"highlights":               highlights,
			"source_table_count":       tableCount,
			"blueprint_status":         bpStatus,
			"associated_bid_project_id": associatedBidID,
		})
	default:
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "不支持的 scope_type"})
	}
}

// GetAskTenderTables 读取招标解析项目提取的完整二维原表（bid_analysis_v3_source_table）。
// 路由：GET /internal/agent/ask/tender/tables?project_id=<id>&table_id=<id>&keyword=<kw>
func (s *svcImpl) GetAskTenderTables(c *gin.Context) {
	userID := middleware.GetInternalAgentUserID(c)
	projectID, err := strconv.ParseInt(strings.TrimSpace(c.Query("project_id")), 10, 64)
	if err != nil || projectID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "project_id 非法"})
		return
	}
	tableID, _ := strconv.ParseInt(strings.TrimSpace(c.Query("table_id")), 10, 64)
	keyword := strings.TrimSpace(c.Query("keyword"))

	db := storage.GetDB().WithContext(c.Request.Context())
	var project model.BidAnalysisV3Project
	if err := db.Where("id = ? AND user_id = ?", projectID, userID).First(&project).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "招标解析项目不存在或无访问权限"})
		return
	}

	q := db.Where("project_id = ? AND run_id = ?", project.ID, project.CurrentRunID)
	if tableID > 0 {
		q = q.Where("id = ?", tableID)
	}
	var rows []*model.BidAnalysisV3SourceTable
	if err := q.Order("page_start ASC, sort_order ASC, id ASC").Limit(40).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "查询招标原表失败"})
		return
	}

	kwLower := strings.ToLower(keyword)
	tables := make([]gin.H, 0, len(rows))
	for _, tb := range rows {
		md := formatSourceTableMarkdown(tb.DataJSON)
		if kwLower != "" {
			if !strings.Contains(strings.ToLower(tb.Caption), kwLower) &&
				!strings.Contains(strings.ToLower(md), kwLower) {
				continue
			}
		}
		tables = append(tables, gin.H{
			"id":           tb.ID,
			"table_ref":    tb.TableRef,
			"caption":      tb.Caption,
			"page_start":   tb.PageStart,
			"page_end":     tb.PageEnd,
			"row_count":    tb.RowCount,
			"column_count": tb.ColumnCount,
			"markdown":     md,
		})
		if len(tables) >= 8 {
			break
		}
	}
	handler.SendOKResp(c, gin.H{"tables": tables})
}

// GetAskIntelNotice 读取 tenderintel 公告完整正文与采集元数据。
// 路由：GET /internal/agent/ask/intel/notice?notice_id=<id>
func (s *svcImpl) GetAskIntelNotice(c *gin.Context) {
	noticeID, err := strconv.ParseInt(strings.TrimSpace(c.Query("notice_id")), 10, 64)
	if err != nil || noticeID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "notice_id 非法"})
		return
	}
	db := storage.GetDB().WithContext(c.Request.Context())
	var notice model.TenderIntelNotice
	if err := db.Where("id = ?", noticeID).First(&notice).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "招标公告不存在"})
		return
	}
	var attachments []map[string]any
	_ = json.Unmarshal([]byte(strings.TrimSpace(notice.Attachments)), &attachments)
	region := strings.TrimSpace(notice.RegionProvince)
	if city := strings.TrimSpace(notice.RegionCity); city != "" && city != region {
		if region != "" {
			region += " / " + city
		} else {
			region = city
		}
	}
	publishDate := ""
	if notice.PublishDate != nil && !notice.PublishDate.IsZero() {
		publishDate = notice.PublishDate.Format("2006-01-02")
	}
	deadlineAt := ""
	if notice.DeadlineAt != nil && !notice.DeadlineAt.IsZero() {
		deadlineAt = notice.DeadlineAt.Format("2006-01-02 15:04:05")
	}
	handler.SendOKResp(c, gin.H{
		"id":            notice.ID,
		"title":         notice.Title,
		"url":           notice.URL,
		"publisher":     notice.Publisher,
		"agency":        notice.Agency,
		"project_code":  notice.ProjectCode,
		"budget_text":   notice.BudgetText,
		"budget_amount": notice.BudgetAmount,
		"region":        region,
		"notice_type":   notice.NoticeType,
		"publish_date":  publishDate,
		"deadline_at":   deadlineAt,
		"body_markdown": notice.BodyMarkdown,
		"body_text":     notice.BodyText,
		"attachments":   attachments,
	})
}

// ActionAddAnalysisFollow 受控写操作：为解析项目添加关注点（用户二次确认后调用）。
// 路由：POST /internal/agent/ask/action/add-follow
func (s *svcImpl) ActionAddAnalysisFollow(c *gin.Context) {
	userID := middleware.GetInternalAgentUserID(c)
	var req struct {
		ProjectID  int64  `json:"project_id"`
		TargetType string `json:"target_type"`
		TargetID   int64  `json:"target_id"`
		Title      string `json:"title"`
		Content    string `json:"content"`
		Remark     string `json:"remark"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ProjectID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "参数非法"})
		return
	}
	follow, statusCode, msg := bidanalysisv3.GetInstance().CreateFollowRecord(
		c.Request.Context(),
		req.ProjectID,
		userID,
		req.TargetType,
		req.TargetID,
		req.Title,
		req.Content,
		req.Remark,
	)
	if statusCode != http.StatusOK {
		c.JSON(statusCode, gin.H{"code": statusCode, "msg": msg})
		return
	}
	handler.SendOKResp(c, gin.H{
		"ok":          true,
		"follow_id":   follow.ID,
		"project_id":  follow.ProjectID,
		"target_type": follow.TargetType,
		"title":       follow.Title,
		"message":     fmt.Sprintf("已将“%s”添加到招标解析项目的“我的关注”列表中。", follow.Title),
	})
}

// ActionCreateBidFromBlueprint 受控写操作：按当前解析蓝图一键创建标书生成项目。
// 路由：POST /internal/agent/ask/action/create-bid
func (s *svcImpl) ActionCreateBidFromBlueprint(c *gin.Context) {
	userID := middleware.GetInternalAgentUserID(c)
	var req struct {
		ProjectID int64 `json:"project_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ProjectID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "project_id 非法"})
		return
	}
	bidProjectID, statusCode, msg := bidanalysisv3.GetInstance().CreateBidProjectFromBlueprint(
		c.Request.Context(),
		req.ProjectID,
		userID,
	)
	if statusCode != http.StatusOK {
		c.JSON(statusCode, gin.H{"code": statusCode, "msg": msg})
		return
	}
	handler.SendOKResp(c, gin.H{
		"ok":             true,
		"bid_project_id": bidProjectID,
		"redirect_url":   fmt.Sprintf("/file-gen/%d", bidProjectID),
		"message":        fmt.Sprintf("已基于标书蓝图成功创建投标文件项目（ID=%d），可前往 /file-gen/%d 核对大纲并开始编写。", bidProjectID, bidProjectID),
	})
}

// ActionTriggerIntelParse 受控写操作：从招标情报公告生成预填参数与直达链接，引导上传正式招标书启动解析。
// 路由：POST /internal/agent/ask/action/intel-parse
func (s *svcImpl) ActionTriggerIntelParse(c *gin.Context) {
	var req struct {
		NoticeID    int64  `json:"notice_id"`
		ProjectName string `json:"project_name"`
		Note        string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.NoticeID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "notice_id 非法"})
		return
	}
	db := storage.GetDB().WithContext(c.Request.Context())
	var notice model.TenderIntelNotice
	if err := db.Where("id = ?", req.NoticeID).First(&notice).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "招标公告不存在"})
		return
	}
	projectName := strings.TrimSpace(req.ProjectName)
	if projectName == "" {
		projectName = strings.TrimSpace(notice.Title)
	}
	q := url.Values{}
	q.Set("prefill_name", projectName)
	q.Set("prefill_url", notice.URL)
	q.Set("prefill_publisher", notice.Publisher)
	q.Set("prefill_source", "intel")
	q.Set("prefill_notice_id", strconv.FormatInt(notice.ID, 10))
	redirectURL := "/bid-analysis?" + q.Encode()

	var attachments []map[string]any
	_ = json.Unmarshal([]byte(strings.TrimSpace(notice.Attachments)), &attachments)

	handler.SendOKResp(c, gin.H{
		"ok":           true,
		"notice_id":    notice.ID,
		"project_name": projectName,
		"source_url":   notice.URL,
		"redirect_url": redirectURL,
		"attachments":  attachments,
		"message":      fmt.Sprintf("已为“%s”准备好招标解析预填入口，请前往 %s 上传正式招标文件即可启动解析。", projectName, redirectURL),
	})
}

// formatSourceTableMarkdown 将 bid_analysis_v3_source_table.data_json 格式化为紧凑的 Markdown 二维表。
func formatSourceTableMarkdown(dataJSON string) string {
	raw := strings.TrimSpace(dataJSON)
	if raw == "" {
		return ""
	}
	// 兼容 {"headers": [...], "rows": [[...]]} 或 {"grid": [[...]]} 或直接 [][]string
	var obj map[string]any
	if json.Unmarshal([]byte(raw), &obj) == nil {
		if md, ok := obj["markdown"].(string); ok && strings.TrimSpace(md) != "" {
			return strings.TrimSpace(md)
		}
		var rows [][]string
		if headers, ok := toStringSlice(obj["headers"]); ok && len(headers) > 0 {
			rows = append(rows, headers)
		}
		if rawRows, ok := to2DStringSlice(obj["rows"]); ok {
			rows = append(rows, rawRows...)
		} else if grid, ok := to2DStringSlice(obj["grid"]); ok {
			rows = append(rows, grid...)
		} else if cells, ok := to2DStringSlice(obj["cells"]); ok {
			rows = append(rows, cells...)
		}
		if len(rows) > 0 {
			return renderMarkdownTable(rows)
		}
	}
	var matrix [][]string
	if json.Unmarshal([]byte(raw), &matrix) == nil && len(matrix) > 0 {
		return renderMarkdownTable(matrix)
	}
	if len(raw) > 2000 {
		return raw[:2000]
	}
	return raw
}

func toStringSlice(v any) ([]string, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		out = append(out, strings.ReplaceAll(strings.TrimSpace(fmt.Sprint(item)), "\n", " "))
	}
	return out, true
}

func to2DStringSlice(v any) ([][]string, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([][]string, 0, len(arr))
	for _, row := range arr {
		if cells, ok := toStringSlice(row); ok && len(cells) > 0 {
			out = append(out, cells)
		}
	}
	return out, len(out) > 0
}

func renderMarkdownTable(rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	cols := 0
	for _, r := range rows {
		if len(r) > cols {
			cols = len(r)
		}
	}
	if cols == 0 {
		return ""
	}
	var b strings.Builder
	writeRow := func(r []string) {
		b.WriteString("|")
		for i := 0; i < cols; i++ {
			cell := ""
			if i < len(r) {
				cell = strings.ReplaceAll(r[i], "|", "\\|")
			}
			b.WriteString(" ")
			b.WriteString(cell)
			b.WriteString(" |")
		}
		b.WriteString("\n")
	}
	writeRow(rows[0])
	b.WriteString("|")
	for i := 0; i < cols; i++ {
		b.WriteString(" --- |")
	}
	b.WriteString("\n")
	maxRows := len(rows)
	if maxRows > 60 {
		maxRows = 60
	}
	for i := 1; i < maxRows; i++ {
		writeRow(rows[i])
	}
	return b.String()
}
