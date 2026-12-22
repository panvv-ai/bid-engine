package bidreview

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
// 标书审核 AI 执行过程轨迹（写入 + 查询）
// ================================================================

type agentTraceDTO struct {
	ID              int64          `json:"id"`
	ProjectID       int64          `json:"project_id"`
	Stage           string         `json:"stage"`
	ChecklistItemID int64          `json:"checklist_item_id"`
	ItemTitle       string         `json:"item_title"`
	StepKey         string         `json:"step_key"`
	Node            string         `json:"node"`
	ToolName        string         `json:"tool_name"`
	Title           string         `json:"title"`
	Status          string         `json:"status"`
	Detail          map[string]any `json:"detail"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

func toAgentTraceDTO(row *model.BidReviewV2AgentTrace) agentTraceDTO {
	detail := map[string]any{}
	if strings.TrimSpace(row.DetailJSON) != "" {
		_ = json.Unmarshal([]byte(row.DetailJSON), &detail)
	}
	return agentTraceDTO{
		ID:              row.ID,
		ProjectID:       row.ProjectID,
		Stage:           row.Stage,
		ChecklistItemID: row.ChecklistItemID,
		ItemTitle:       row.ItemTitle,
		StepKey:         row.StepKey,
		Node:            row.Node,
		ToolName:        row.ToolName,
		Title:           row.Title,
		Status:          row.Status,
		Detail:          detail,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
}

func (s *svcImpl) recordAgentTraceEvent(
	ctx context.Context,
	projectID int64,
	defaultStage string,
	evt agentclient.AgentTraceEventPayload,
	fallbackItemTitle string,
) {
	if projectID <= 0 || strings.TrimSpace(evt.Title) == "" {
		return
	}
	stage := firstNonEmpty(strings.TrimSpace(evt.Stage), defaultStage)
	status := firstNonEmpty(strings.TrimSpace(evt.Status), "done")
	detailJSON := "{}"
	if len(evt.Detail) > 0 {
		if raw, err := json.Marshal(evt.Detail); err == nil {
			detailJSON = string(raw)
		}
	}
	row := &model.BidReviewV2AgentTrace{
		ProjectID:       projectID,
		Stage:           truncateRunes(stage, 32),
		ChecklistItemID: evt.ItemID,
		ItemTitle:       truncateRunes(firstNonEmpty(evt.ItemTitle, fallbackItemTitle), 240),
		StepKey:         truncateRunes(strings.TrimSpace(evt.StepKey), 120),
		Node:            truncateRunes(strings.TrimSpace(evt.Node), 60),
		ToolName:        truncateRunes(strings.TrimSpace(evt.ToolName), 60),
		Title:           truncateRunes(strings.TrimSpace(evt.Title), 240),
		Status:          truncateRunes(status, 32),
		DetailJSON:      detailJSON,
	}
	if err := s.repo.UpsertAgentTrace(ctx, row); err != nil {
		s.logger.Debugw("写入审标执行轨迹失败（忽略，不阻断主流程）",
			"project_id", projectID, "step_key", evt.StepKey, "err", err)
	}
}

func (s *svcImpl) recordLocalTraceStep(
	ctx context.Context,
	projectID int64,
	stage string,
	itemID int64,
	itemTitle, stepKey, node, toolName, title, status string,
	detail map[string]any,
) {
	s.recordAgentTraceEvent(ctx, projectID, stage, agentclient.AgentTraceEventPayload{
		Stage:     stage,
		ItemID:    itemID,
		ItemTitle: itemTitle,
		StepKey:   stepKey,
		Node:      node,
		ToolName:  toolName,
		Title:     title,
		Status:    status,
		Detail:    detail,
	}, itemTitle)
}

// GetAgentTraces 查询标书审核 AI 执行过程轨迹（支持按阶段、检查项筛选，供前端实时展示与事后回放）
func (s *svcImpl) GetAgentTraces(c *gin.Context) {
	projectID := parseInt64(c.Query("project_id"))
	if projectID <= 0 {
		c.JSON(400, gin.H{"code": 400, "msg": "project_id 不能为空"})
		return
	}
	ctx := c.Request.Context()
	userID := entity.GetUserIDFromCtx(c)
	proj, err := s.repo.GetProjectForUser(ctx, userID, projectID)
	if err != nil || proj == nil {
		c.JSON(404, gin.H{"code": 404, "msg": "项目不存在"})
		return
	}
	stage := strings.TrimSpace(c.Query("stage"))
	itemID := parseInt64(c.Query("item_id"))
	limit := int(parseInt64(c.Query("limit")))
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.repo.ListAgentTraces(ctx, projectID, stage, itemID, limit)
	if err != nil {
		s.logger.Errorw("查询审标执行轨迹失败", "project_id", projectID, "err", err)
		c.JSON(500, gin.H{"code": 500, "msg": "查询执行轨迹失败"})
		return
	}
	items := make([]agentTraceDTO, 0, len(rows))
	for _, r := range rows {
		items = append(items, toAgentTraceDTO(r))
	}
	c.JSON(200, gin.H{
		"code": 200,
		"data": gin.H{
			"project_id": projectID,
			"status":     proj.Status,
			"stage":      proj.Stage,
			"items":      items,
		},
	})
}
