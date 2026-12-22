package bidanalysisv3

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/entity"
	"bid-engine/pkg/repo/agentclient"
)

// ================================================================
// 招标解析 V3 深度洞察 AI 执行过程轨迹（写入 + 查询）
// ================================================================

type analysisAgentTraceDTO struct {
	ID        int64          `json:"id"`
	ProjectID int64          `json:"project_id"`
	RunID     int64          `json:"run_id"`
	Stage     string         `json:"stage"`
	StepKey   string         `json:"step_key"`
	Node      string         `json:"node"`
	ToolName  string         `json:"tool_name"`
	Title     string         `json:"title"`
	Status    string         `json:"status"`
	Detail    map[string]any `json:"detail"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

func (s *Service) deleteInsightTracesByRun(ctx context.Context, projectID, runID int64) {
	if projectID <= 0 || runID <= 0 {
		return
	}
	if err := s.repo.DB().WithContext(ctx).
		Where("project_id = ? AND run_id = ?", projectID, runID).
		Delete(&model.BidAnalysisV3AgentTrace{}).Error; err != nil {
		s.logger.Debugw("清理洞察轨迹失败（忽略）", "project_id", projectID, "run_id", runID, "err", err)
	}
}

func (s *Service) recordInsightTrace(ctx context.Context, projectID, runID int64, evt agentclient.AgentTraceEventPayload) {
	if projectID <= 0 || runID <= 0 || strings.TrimSpace(evt.Title) == "" {
		return
	}
	stage := strings.TrimSpace(evt.Stage)
	if stage == "" {
		stage = "content_consolidating"
	}
	status := strings.TrimSpace(evt.Status)
	if status == "" {
		status = "done"
	}
	detailJSON := "{}"
	if len(evt.Detail) > 0 {
		if raw, err := json.Marshal(evt.Detail); err == nil {
			detailJSON = string(raw)
		}
	}
	stepKey := truncateRunes(strings.TrimSpace(evt.StepKey), 120)
	title := truncateRunes(strings.TrimSpace(evt.Title), 240)
	node := truncateRunes(strings.TrimSpace(evt.Node), 60)
	toolName := truncateRunes(strings.TrimSpace(evt.ToolName), 60)

	db := s.repo.DB().WithContext(ctx)
	if stepKey != "" {
		var existing model.BidAnalysisV3AgentTrace
		if err := db.Where("project_id = ? AND run_id = ? AND step_key = ?", projectID, runID, stepKey).
			Order("id DESC").First(&existing).Error; err == nil && existing.ID > 0 {
			updates := map[string]any{
				"status":      status,
				"title":       title,
				"detail_json": detailJSON,
			}
			if toolName != "" {
				updates["tool_name"] = toolName
			}
			_ = db.Model(&model.BidAnalysisV3AgentTrace{}).Where("id = ?", existing.ID).Updates(updates).Error
			return
		}
	}
	_ = db.Create(&model.BidAnalysisV3AgentTrace{
		ProjectID:  projectID,
		RunID:      runID,
		Stage:      stage,
		StepKey:    stepKey,
		Node:       node,
		ToolName:   toolName,
		Title:      title,
		Status:     status,
		DetailJSON: detailJSON,
	}).Error
}

// GetAgentTraces 查询招标解析 V3 深度洞察 AI 执行过程轨迹
func (s *Service) GetAgentTraces(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	p, err := s.repo.Project(ctx, id, entity.GetUserIDFromCtx(c))
	if err != nil || p == nil {
		c.JSON(404, gin.H{"code": 404, "msg": "项目不存在"})
		return
	}
	runID := p.CurrentRunID
	var latestRun model.BidAnalysisV3ParseRun
	if err := s.repo.DB().WithContext(ctx).
		Where("project_id = ?", p.ID).
		Order("id DESC").
		First(&latestRun).Error; err == nil && latestRun.ID > 0 {
		runID = latestRun.ID
	}
	if qRun := strings.TrimSpace(c.Query("run_id")); qRun != "" {
		if parsed, okID := parsePositiveInt64(qRun); okID {
			runID = parsed
		}
	}
	rows := make([]*model.BidAnalysisV3AgentTrace, 0)
	if runID > 0 {
		if err := s.repo.DB().WithContext(ctx).
			Where("project_id = ? AND run_id = ?", p.ID, runID).
			Order("id ASC").
			Limit(300).
			Find(&rows).Error; err != nil {
			s.logger.Errorw("查询洞察执行轨迹失败", "project_id", p.ID, "run_id", runID, "err", err)
			c.JSON(500, gin.H{"code": 500, "msg": "查询执行轨迹失败"})
			return
		}
	}
	items := make([]analysisAgentTraceDTO, 0, len(rows))
	for _, r := range rows {
		detail := map[string]any{}
		if strings.TrimSpace(r.DetailJSON) != "" {
			_ = json.Unmarshal([]byte(r.DetailJSON), &detail)
		}
		items = append(items, analysisAgentTraceDTO{
			ID:        r.ID,
			ProjectID: r.ProjectID,
			RunID:     r.RunID,
			Stage:     r.Stage,
			StepKey:   r.StepKey,
			Node:      r.Node,
			ToolName:  r.ToolName,
			Title:     r.Title,
			Status:    r.Status,
			Detail:    detail,
			CreatedAt: r.CreatedAt,
			UpdatedAt: r.UpdatedAt,
		})
	}
	c.JSON(200, gin.H{
		"code": 200,
		"data": gin.H{
			"project_id": p.ID,
			"run_id":     runID,
			"status":     p.Status,
			"items":      items,
		},
	})
}

func parsePositiveInt64(raw string) (int64, bool) {
	var n int64
	for _, ch := range raw {
		if ch < '0' || ch > '9' {
			return 0, false
		}
		n = n*10 + int64(ch-'0')
	}
	return n, n > 0
}
