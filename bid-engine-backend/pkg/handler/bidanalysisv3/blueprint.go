package bidanalysisv3

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/entity"
	"bid-engine/pkg/repo/agentclient"
	"bid-engine/pkg/repo/taskqueue"
	"bid-engine/pkg/service/biddoc"
	"bid-engine/pkg/service/bidparse"
)

type BlueprintPayload struct {
	ProjectID    int64 `json:"project_id"`
	RunID        int64 `json:"run_id"`
	GenerationID int64 `json:"generation_id"`
	UserID       int64 `json:"user_id"`
}

type BlueprintTaskHandler struct{ Svc *Service }

var (
	errBlueprintNotReady = errors.New("标书蓝图尚未生成完成")
	errBlueprintEmpty    = errors.New("标书蓝图没有可用章节")
	reBlueprintChapter   = regexp.MustCompile(`^第[一二三四五六七八九十百0-9]+章\s+`)
	reBlueprintDotted    = regexp.MustCompile(`^\d+(\.\d+)+\s+`)
)

// blueprintTaskError 携带任务级错误与是否可重试标记：
// LLM 基础设施故障（不可达/限流/超时）可自动退避重试；
// 内容校验失败、来源数据失效等属于不可重试错误，直接进入终态。
type blueprintTaskError struct {
	err       error
	retryable bool
}

func (e blueprintTaskError) Error() string { return e.err.Error() }

func (e blueprintTaskError) NonRetryable() bool { return !e.retryable }

func (h *BlueprintTaskHandler) Handle(ctx context.Context, task *taskqueue.Task) error {
	var payload BlueprintPayload
	if err := json.Unmarshal([]byte(task.Payload), &payload); err != nil {
		return fmt.Errorf("解析标书蓝图任务失败: %w", err)
	}
	if err := h.Svc.runBlueprintGenerationV2(ctx, payload); err != nil {
		_ = h.Svc.repo.DB().WithContext(ctx).Model(&model.BidAnalysisV3BlueprintGeneration{}).
			Where("id=? AND status<>'invalidated'", payload.GenerationID).
			Updates(map[string]any{"status": "failed", "last_error": blueprintUserError(err), "completed_at": time.Now()}).Error
		return blueprintTaskError{err: err, retryable: isLLMInfraError(err)}
	}
	return nil
}

func blueprintUserError(err error) string {
	if err == nil {
		return "标书蓝图生成未能完成，请重新尝试。"
	}
	if isLLMInfraError(err) {
		return "LLM 服务暂不可用（网络或服务限流），请稍后重新尝试。"
	}
	message := err.Error()
	if strings.Contains(message, "来源解析运行已失效") {
		return "来源解析结果已经更新，请使用当前解析结果重新生成。"
	}
	if strings.Contains(message, "未配置") {
		return message
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(message, "超时") || strings.Contains(strings.ToLower(message), "deadline exceeded") {
		return "标书蓝图规划耗时较长已超时，请稍后重新尝试。"
	}
	return "标书蓝图生成未能完成，请重新尝试。"
}

func (s *Service) enqueueBlueprint(ctx context.Context, generation *model.BidAnalysisV3BlueprintGeneration, userID int64) (string, error) {
	claim := fmt.Sprintf("claim:%d:%d", generation.ID, time.Now().UnixNano())
	claimed := s.repo.DB().WithContext(ctx).Model(&model.BidAnalysisV3BlueprintGeneration{}).
		Where("id=? AND status='pending' AND task_id=''", generation.ID).
		Update("task_id", claim)
	if claimed.Error != nil {
		return "", claimed.Error
	}
	if claimed.RowsAffected == 0 {
		var current model.BidAnalysisV3BlueprintGeneration
		if err := s.repo.DB().WithContext(ctx).First(&current, generation.ID).Error; err != nil {
			return "", err
		}
		generation.TaskID = current.TaskID
		generation.Status = current.Status
		return current.TaskID, nil
	}
	taskID, err := s.queue.Enqueue(ctx, blueprintQueueType, BlueprintPayload{ProjectID: generation.ProjectID, RunID: generation.RunID, GenerationID: generation.ID, UserID: userID}, taskqueue.EnqueueOpts{Priority: taskqueue.TaskPriorityHigh, ProjectID: generation.ProjectID, UserID: userID})
	if err != nil {
		_ = s.repo.DB().WithContext(ctx).Model(&model.BidAnalysisV3BlueprintGeneration{}).
			Where("id=? AND task_id=?", generation.ID, claim).
			Updates(map[string]any{"task_id": "", "status": "failed", "last_error": "蓝图生成任务未能启动，请重新尝试。", "completed_at": time.Now()}).Error
		return "", err
	}
	err = s.repo.DB().WithContext(ctx).Model(generation).Where("task_id=?", claim).Updates(map[string]any{"task_id": taskID, "status": "pending", "last_error": ""}).Error
	generation.TaskID = taskID
	return taskID, err
}

func (s *Service) GetBlueprint(c *gin.Context) {
	projectID, ok := parseID(c, "id")
	if !ok {
		return
	}
	p, err := s.repo.Project(c, projectID, entity.GetUserIDFromCtx(c))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "项目不存在"})
		return
	}
	generation, err := s.latestBlueprintGeneration(c.Request.Context(), projectID, p.CurrentRunID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusOK, gin.H{"code": 200, "data": gin.H{
			"status":                  "not_generated",
			"generation":              nil,
			"nodes":                   []any{},
			"coverage_report":         nil,
			"traces":                  []any{},
			"associated_bid_projects": s.associatedBidsForRun(c.Request.Context(), projectID, p.CurrentRunID),
		}})
		return
	}
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "msg": "加载标书蓝图失败"})
		return
	}
	var nodesWithSpec []blueprintNodeWithSpec
	if generation.Status == "succeeded" {
		var nodes []*model.BidAnalysisV3Blueprint
		if err := s.repo.DB().WithContext(c).Where("blueprint_generation_id=? AND suggestion_status<>'removed'", generation.ID).Order("level,sort_order,id").Find(&nodes).Error; err != nil {
			c.JSON(500, gin.H{"code": 500, "msg": "加载标书蓝图节点失败"})
			return
		}
		nodes = normalizeBlueprintNodesForOutline(nodes)
		nodesWithSpec = s.attachSpecsToNodes(c.Request.Context(), generation.ID, nodes)
	} else {
		nodesWithSpec = []blueprintNodeWithSpec{}
	}

	var coverageReport *agentclient.BlueprintCoverageReport
	if strings.TrimSpace(generation.CoverageReportJSON) != "" {
		var parsed agentclient.BlueprintCoverageReport
		if json.Unmarshal([]byte(generation.CoverageReportJSON), &parsed) == nil {
			coverageReport = &parsed
		}
	}
	traces := []blueprintTraceItem{}
	if strings.TrimSpace(generation.TraceJSON) != "" {
		_ = json.Unmarshal([]byte(generation.TraceJSON), &traces)
	}

	c.JSON(200, gin.H{"code": 200, "data": gin.H{
		"status":                  generation.Status,
		"generation":              generation,
		"nodes":                   nodesWithSpec,
		"coverage_report":         coverageReport,
		"traces":                  traces,
		"progress":                computeBlueprintProgress(generation.Status, traces),
		"langfuse_trace_url":      extractLangfuseURLFromTraces(traces),
		"associated_bid_projects": s.associatedBidsForRun(c.Request.Context(), projectID, p.CurrentRunID),
	}})
}

type blueprintCreateReq struct {
	Regenerate bool `json:"regenerate"`
}

func (s *Service) CreateBlueprint(c *gin.Context) {
	projectID, ok := parseID(c, "id")
	if !ok {
		return
	}
	var req blueprintCreateReq
	_ = c.ShouldBindJSON(&req)
	userID := entity.GetUserIDFromCtx(c)
	p, err := s.repo.Project(c, projectID, userID)
	if err != nil {
		c.JSON(404, gin.H{"code": 404, "msg": "项目不存在"})
		return
	}
	if p.Status != "succeeded" && p.Status != "succeeded_with_warnings" {
		c.JSON(409, gin.H{"code": 409, "msg": "招标解析完成后才能生成标书蓝图"})
		return
	}

	var generation *model.BidAnalysisV3BlueprintGeneration
	var conflictMsg string
	err = s.repo.DB().WithContext(c).Transaction(func(tx *gorm.DB) error {
		var latest model.BidAnalysisV3BlueprintGeneration
		findErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("project_id=? AND run_id=? AND status<>'invalidated'", projectID, p.CurrentRunID).
			Order("id DESC").
			First(&latest).Error

		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			generation = &model.BidAnalysisV3BlueprintGeneration{
				ProjectID:     projectID,
				RunID:         p.CurrentRunID,
				Version:       1,
				Status:        "pending",
				EngineVersion: blueprintEngineLangGraphV2,
			}
			return tx.Create(generation).Error
		}
		if findErr != nil {
			return findErr
		}

		// 若当前已有进行中的生成任务，直接幂等返回避免重复入队
		if latest.Status == "running" || (latest.Status == "pending" && latest.TaskID != "") {
			generation = &latest
			return nil
		}

		if latest.Status == "succeeded" && !req.Regenerate {
			generation = &latest
			conflictMsg = "当前解析结果已生成标书蓝图"
			return nil
		}

		// 允许对同一招标解析项目（含已关联过投标书的项目）基于新引擎生成新版本蓝图：
		// - 若上一版已关联投标书（associated_bid_project_id > 0），保持上一版及其节点/快照原封不动，新建 version+1 版本；
		// - 若上一版未关联投标书（succeeded 或 failed），同样创建新版本并将旧未关联版本标记为 invalidated，避免并发读写冲突。
		if latest.AssociatedBidProjectID == 0 {
			if err := tx.Model(&latest).Update("status", "invalidated").Error; err != nil {
				return err
			}
		}
		nextVer := latest.Version + 1
		if nextVer < 1 {
			nextVer = 1
		}
		generation = &model.BidAnalysisV3BlueprintGeneration{
			ProjectID:     projectID,
			RunID:         p.CurrentRunID,
			Version:       nextVer,
			Status:        "pending",
			EngineVersion: blueprintEngineLangGraphV2,
		}
		return tx.Create(generation).Error
	})
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "msg": "创建蓝图生成任务失败"})
		return
	}
	if conflictMsg != "" {
		c.JSON(409, gin.H{"code": 409, "msg": conflictMsg, "data": generation})
		return
	}
	if generation.Status == "running" || (generation.Status == "pending" && generation.TaskID != "") {
		c.JSON(200, gin.H{"code": 200, "data": generation})
		return
	}

	taskID, err := s.enqueueBlueprint(c, generation, userID)
	if err != nil {
		_ = s.repo.DB().WithContext(c).Model(generation).Updates(map[string]any{"status": "failed", "last_error": "蓝图生成任务未能启动，请重新尝试。"}).Error
		c.JSON(500, gin.H{"code": 500, "msg": "蓝图生成任务入队失败"})
		return
	}
	generation.TaskID = taskID
	c.JSON(200, gin.H{"code": 200, "data": generation})
}

func (s *Service) RetryBlueprint(c *gin.Context) {
	projectID, ok := parseID(c, "id")
	if !ok {
		return
	}
	userID := entity.GetUserIDFromCtx(c)
	p, err := s.repo.Project(c, projectID, userID)
	if err != nil {
		c.JSON(404, gin.H{"code": 404, "msg": "项目不存在"})
		return
	}
	generation, err := s.latestBlueprintGeneration(c.Request.Context(), projectID, p.CurrentRunID)
	if err != nil {
		c.JSON(404, gin.H{"code": 404, "msg": "蓝图生成记录不存在"})
		return
	}
	if generation.Status != "failed" {
		c.JSON(409, gin.H{"code": 409, "msg": "只有生成失败的蓝图可以重新尝试"})
		return
	}
	if err := s.repo.DB().WithContext(c).Model(generation).Updates(map[string]any{
		"status":         "pending",
		"task_id":        "",
		"last_error":     "",
		"completed_at":   nil,
		"engine_version": blueprintEngineLangGraphV2,
		"trace_json":     "[]",
	}).Error; err != nil {
		c.JSON(500, gin.H{"code": 500, "msg": "重置蓝图任务失败"})
		return
	}
	if _, err := s.enqueueBlueprint(c, generation, userID); err != nil {
		_ = s.repo.DB().WithContext(c).Model(generation).Updates(map[string]any{"status": "failed", "last_error": "蓝图生成任务未能启动，请重新尝试。", "completed_at": time.Now()}).Error
		c.JSON(500, gin.H{"code": 500, "msg": "蓝图生成任务入队失败"})
		return
	}
	c.JSON(200, gin.H{"code": 200, "data": generation})
}

// stripBlueprintTitlePrefix 剥除标题开头的编号前缀（“第一章 ”/“1.1 ”/“1.1.1 ”…），
// 保留纯标题文本；用于人工编辑标题落库前的归一化。
func stripBlueprintTitlePrefix(title string) string {
	t := strings.TrimSpace(title)
	for i := 0; i < 2; i++ {
		loc := reBlueprintChapter.FindStringIndex(t)
		if loc != nil && loc[0] == 0 {
			t = strings.TrimSpace(t[loc[1]:])
			continue
		}
		loc = reBlueprintDotted.FindStringIndex(t)
		if loc != nil && loc[0] == 0 {
			t = strings.TrimSpace(t[loc[1]:])
			continue
		}
		break
	}
	return t
}

// renumberBlueprintTitlesInDB 把某次蓝图生成的全部可见节点按树序重新编号并写回 DB。
// 新增/移动/删除/采纳/移除建议等任何结构变更后都应调用，保证落库编号始终与树一致。
func renumberBlueprintTitlesInDB(db *gorm.DB, generationID int64) error {
	var nodes []*model.BidAnalysisV3Blueprint
	if err := db.Where("blueprint_generation_id=? AND suggestion_status<>'removed'", generationID).Order("id").Find(&nodes).Error; err != nil {
		return err
	}
	if len(nodes) == 0 {
		return nil
	}
	for _, node := range normalizeBlueprintNodesForOutline(nodes) {
		if err := db.Model(&model.BidAnalysisV3Blueprint{}).Where("id=?", node.ID).UpdateColumn("title", node.Title).Error; err != nil {
			return err
		}
	}
	return nil
}

type blueprintNodeRequest struct {
	Title     string `json:"title"`
	ParentID  int64  `json:"parent_id"`
	SortOrder int32  `json:"sort_order"`
}

func (s *Service) AddBlueprintNode(c *gin.Context) {
	projectID, ok := parseID(c, "id")
	if !ok {
		return
	}
	var req blueprintNodeRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Title) == "" {
		c.JSON(400, gin.H{"code": 400, "msg": "章节标题不能为空"})
		return
	}
	generation, err := s.editableBlueprint(c, projectID, entity.GetUserIDFromCtx(c))
	if err != nil {
		c.JSON(409, gin.H{"code": 409, "msg": err.Error()})
		return
	}
	title := strings.TrimSpace(req.Title)
	if req.ParentID > 0 {
		title = stripBlueprintTitlePrefix(title)
	}
	if title == "" {
		c.JSON(400, gin.H{"code": 400, "msg": "章节标题不能为空"})
		return
	}
	node := &model.BidAnalysisV3Blueprint{ProjectID: projectID, RunID: generation.RunID, BlueprintGenerationID: generation.ID, ParentID: req.ParentID, Level: 1, SortOrder: req.SortOrder, Title: title, ClauseIdsJSON: "[]", MaterialIdsJSON: "[]", EvidenceIdsJSON: "[]", NodeSource: "user_added", SuggestionStatus: "accepted", IsUserAdded: true}
	if req.ParentID > 0 {
		var parent model.BidAnalysisV3Blueprint
		if err := s.repo.DB().WithContext(c).Where("id=? AND blueprint_generation_id=? AND suggestion_status<>'removed'", req.ParentID, generation.ID).First(&parent).Error; err != nil {
			c.JSON(400, gin.H{"code": 400, "msg": "父章节不存在"})
			return
		}
		node.Level = parent.Level + 1
	}
	if node.Level > 6 {
		c.JSON(400, gin.H{"code": 400, "msg": "章节层级不能超过 6 级"})
		return
	}
	if node.SortOrder <= 0 {
		if err := s.repo.DB().WithContext(c).Model(&model.BidAnalysisV3Blueprint{}).Where("blueprint_generation_id=? AND parent_id=?", generation.ID, req.ParentID).Select("COALESCE(MAX(sort_order),0)+1").Scan(&node.SortOrder).Error; err != nil {
			c.JSON(500, gin.H{"code": 500, "msg": "计算章节顺序失败"})
			return
		}
	}
	if err := s.repo.DB().WithContext(c).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(node).Error; err != nil {
			return err
		}
		return renumberBlueprintTitlesInDB(tx, generation.ID)
	}); err != nil {
		c.JSON(500, gin.H{"code": 500, "msg": "新增章节失败"})
		return
	}
	if err := s.repo.DB().WithContext(c).First(node, node.ID).Error; err != nil {
		c.JSON(500, gin.H{"code": 500, "msg": "加载新增章节失败"})
		return
	}
	c.JSON(200, gin.H{"code": 200, "data": node})
}

func (s *Service) UpdateBlueprintNode(c *gin.Context) {
	nodeID, ok := parseID(c, "nodeId")
	if !ok {
		return
	}
	var req blueprintNodeRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Title) == "" {
		c.JSON(400, gin.H{"code": 400, "msg": "章节标题不能为空"})
		return
	}
	title := strings.TrimSpace(req.Title)
	if req.ParentID > 0 {
		title = stripBlueprintTitlePrefix(title)
	}
	if title == "" {
		c.JSON(400, gin.H{"code": 400, "msg": "章节标题不能为空"})
		return
	}
	var node model.BidAnalysisV3Blueprint
	if err := s.repo.DB().WithContext(c).First(&node, nodeID).Error; err != nil {
		c.JSON(404, gin.H{"code": 404, "msg": "章节不存在"})
		return
	}
	if _, err := s.editableBlueprint(c, node.ProjectID, entity.GetUserIDFromCtx(c)); err != nil {
		c.JSON(409, gin.H{"code": 409, "msg": err.Error()})
		return
	}
	if node.IsLocked && req.ParentID != node.ParentID {
		c.JSON(409, gin.H{"code": 409, "msg": "招标文件明确要求的章节不能调整层级"})
		return
	}
	level := int32(1)
	if req.ParentID > 0 {
		if req.ParentID == node.ID {
			c.JSON(400, gin.H{"code": 400, "msg": "章节不能作为自己的父章节"})
			return
		}
		var parent model.BidAnalysisV3Blueprint
		if err := s.repo.DB().WithContext(c).Where("id=? AND blueprint_generation_id=?", req.ParentID, node.BlueprintGenerationID).First(&parent).Error; err != nil {
			c.JSON(400, gin.H{"code": 400, "msg": "父章节不存在"})
			return
		}
		var treeRows []struct {
			ID       int64
			ParentID int64
			Level    int32
		}
		if err := s.repo.DB().WithContext(c).Model(&model.BidAnalysisV3Blueprint{}).
			Select("id,parent_id").Where("blueprint_generation_id=?", node.BlueprintGenerationID).Scan(&treeRows).Error; err != nil {
			c.JSON(500, gin.H{"code": 500, "msg": "校验章节层级失败"})
			return
		}
		parents := make(map[int64]int64, len(treeRows))
		for _, row := range treeRows {
			parents[row.ID] = row.ParentID
		}
		ancestor := req.ParentID
		for steps := 0; ancestor > 0 && steps <= len(parents); steps++ {
			if ancestor == node.ID {
				c.JSON(400, gin.H{"code": 400, "msg": "不能把章节移动到自己的子章节下"})
				return
			}
			ancestor = parents[ancestor]
		}
		level = parent.Level + 1
	}
	levelDelta := level - node.Level
	descendantIDs := make([]int64, 0)
	if levelDelta != 0 {
		var treeRows []struct {
			ID       int64
			ParentID int64
			Level    int32
		}
		if err := s.repo.DB().WithContext(c).Model(&model.BidAnalysisV3Blueprint{}).Select("id,parent_id,level").Where("blueprint_generation_id=?", node.BlueprintGenerationID).Scan(&treeRows).Error; err != nil {
			c.JSON(500, gin.H{"code": 500, "msg": "校验子章节层级失败"})
			return
		}
		parents := make(map[int64]int64, len(treeRows))
		for _, row := range treeRows {
			parents[row.ID] = row.ParentID
		}
		for _, row := range treeRows {
			ancestor := row.ParentID
			for steps := 0; ancestor > 0 && steps <= len(parents); steps++ {
				if ancestor == node.ID {
					if row.Level+levelDelta > 6 {
						c.JSON(400, gin.H{"code": 400, "msg": "调整后章节层级不能超过 6 级"})
						return
					}
					descendantIDs = append(descendantIDs, row.ID)
					break
				}
				ancestor = parents[ancestor]
			}
		}
	}
	if level > 6 {
		c.JSON(400, gin.H{"code": 400, "msg": "章节层级不能超过 6 级"})
		return
	}
	if err := s.repo.DB().WithContext(c).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&node).Updates(map[string]any{"title": title, "parent_id": req.ParentID, "level": level, "sort_order": req.SortOrder}).Error; err != nil {
			return err
		}
		if len(descendantIDs) > 0 {
			if err := tx.Model(&model.BidAnalysisV3Blueprint{}).Where("id IN ?", descendantIDs).UpdateColumn("level", gorm.Expr("level + ?", levelDelta)).Error; err != nil {
				return err
			}
		}
		return renumberBlueprintTitlesInDB(tx, node.BlueprintGenerationID)
	}); err != nil {
		c.JSON(500, gin.H{"code": 500, "msg": "保存章节失败"})
		return
	}
	if err := s.repo.DB().WithContext(c).First(&node, nodeID).Error; err != nil {
		c.JSON(500, gin.H{"code": 500, "msg": "加载章节失败"})
		return
	}
	c.JSON(200, gin.H{"code": 200, "data": node})
}

func (s *Service) DeleteBlueprintNode(c *gin.Context)       { s.setBlueprintNodeState(c, "delete") }
func (s *Service) AdoptBlueprintNode(c *gin.Context)        { s.setBlueprintNodeState(c, "adopt") }
func (s *Service) RemoveBlueprintSuggestion(c *gin.Context) { s.setBlueprintNodeState(c, "remove") }

func (s *Service) MoveBlueprintNode(c *gin.Context) {
	nodeID, ok := parseID(c, "nodeId")
	if !ok {
		return
	}
	var req struct {
		Direction string `json:"direction"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.Direction != "up" && req.Direction != "down") {
		c.JSON(400, gin.H{"code": 400, "msg": "direction 仅支持 up 或 down"})
		return
	}
	var node model.BidAnalysisV3Blueprint
	if err := s.repo.DB().WithContext(c).First(&node, nodeID).Error; err != nil {
		c.JSON(404, gin.H{"code": 404, "msg": "章节不存在"})
		return
	}
	if _, err := s.editableBlueprint(c, node.ProjectID, entity.GetUserIDFromCtx(c)); err != nil {
		c.JSON(409, gin.H{"code": 409, "msg": err.Error()})
		return
	}
	err := s.repo.DB().WithContext(c).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&node, nodeID).Error; err != nil {
			return err
		}
		var sibling model.BidAnalysisV3Blueprint
		q := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("blueprint_generation_id=? AND parent_id=? AND suggestion_status<>'removed' AND id<>?", node.BlueprintGenerationID, node.ParentID, node.ID)
		if req.Direction == "up" {
			q = q.Where("sort_order<?", node.SortOrder).Order("sort_order DESC,id DESC")
		} else {
			q = q.Where("sort_order>?", node.SortOrder).Order("sort_order,id")
		}
		if err := q.First(&sibling).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		if err := tx.Model(&sibling).Update("sort_order", node.SortOrder).Error; err != nil {
			return err
		}
		if err := tx.Model(&node).Update("sort_order", sibling.SortOrder).Error; err != nil {
			return err
		}
		return renumberBlueprintTitlesInDB(tx, node.BlueprintGenerationID)
	})
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "msg": "调整章节顺序失败"})
		return
	}
	c.JSON(200, gin.H{"code": 200})
}

func (s *Service) setBlueprintNodeState(c *gin.Context, action string) {
	nodeID, ok := parseID(c, "nodeId")
	if !ok {
		return
	}
	var node model.BidAnalysisV3Blueprint
	if err := s.repo.DB().WithContext(c).First(&node, nodeID).Error; err != nil {
		c.JSON(404, gin.H{"code": 404, "msg": "章节不存在"})
		return
	}
	if _, err := s.editableBlueprint(c, node.ProjectID, entity.GetUserIDFromCtx(c)); err != nil {
		c.JSON(409, gin.H{"code": 409, "msg": err.Error()})
		return
	}
	if action == "delete" && (node.IsLocked || node.NodeSource == "tender_required") {
		c.JSON(409, gin.H{"code": 409, "msg": "招标文件明确要求的章节不能删除"})
		return
	}
	if (action == "adopt" || action == "remove") && node.NodeSource != "ai_suggested" {
		c.JSON(409, gin.H{"code": 409, "msg": "只有 AI 建议章节可以采纳或移除"})
		return
	}
	updates := map[string]any{}
	switch action {
	case "adopt":
		updates["suggestion_status"] = "accepted"
	case "remove":
		updates["suggestion_status"] = "removed"
	default:
		if err := s.repo.DB().WithContext(c).Transaction(func(tx *gorm.DB) error {
			var allIDs []int64
			if err := tx.Raw(`WITH RECURSIVE node_tree AS (
SELECT id FROM bid_analysis_v3_blueprint WHERE id=? AND blueprint_generation_id=?
UNION ALL
SELECT child.id FROM bid_analysis_v3_blueprint child JOIN node_tree parent ON child.parent_id=parent.id WHERE child.blueprint_generation_id=?
) SELECT id FROM node_tree`, node.ID, node.BlueprintGenerationID, node.BlueprintGenerationID).Scan(&allIDs).Error; err != nil {
				return err
			}
			if len(allIDs) > 0 {
				if err := tx.Where("node_id IN ?", allIDs).Delete(&model.BidBlueprintNodeSpec{}).Error; err != nil {
					return err
				}
				if err := tx.Where("id IN ?", allIDs).Delete(&model.BidAnalysisV3Blueprint{}).Error; err != nil {
					return err
				}
			}
			return renumberBlueprintTitlesInDB(tx, node.BlueprintGenerationID)
		}); err != nil {
			c.JSON(500, gin.H{"code": 500, "msg": "删除章节失败"})
			return
		}
		c.JSON(200, gin.H{"code": 200})
		return
	}
	if err := s.repo.DB().WithContext(c).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&node).Updates(updates).Error; err != nil {
			return err
		}
		return renumberBlueprintTitlesInDB(tx, node.BlueprintGenerationID)
	}); err != nil {
		c.JSON(500, gin.H{"code": 500, "msg": "更新建议状态失败"})
		return
	}
	c.JSON(200, gin.H{"code": 200})
}

func (s *Service) editableBlueprint(ctx context.Context, projectID, userID int64) (*model.BidAnalysisV3BlueprintGeneration, error) {
	p, err := s.repo.Project(ctx, projectID, userID)
	if err != nil {
		return nil, fmt.Errorf("项目不存在")
	}
	generation, err := s.latestBlueprintGeneration(ctx, projectID, p.CurrentRunID)
	if err != nil || generation.Status != "succeeded" {
		return nil, fmt.Errorf("当前标书蓝图不可编辑")
	}
	if generation.AssociatedBidProjectID > 0 {
		return nil, fmt.Errorf("当前版本蓝图已用于创建投标书，如需调整请点击“重新生成”创建新版蓝图")
	}
	return generation, nil
}

func (s *Service) CreateBidFromBlueprint(c *gin.Context) {
	projectID, ok := parseID(c, "id")
	if !ok {
		return
	}
	userID := entity.GetUserIDFromCtx(c)
	bidProjectID, statusCode, msg := s.CreateBidProjectFromBlueprint(c.Request.Context(), projectID, userID)
	if statusCode != 200 {
		c.JSON(statusCode, gin.H{"code": statusCode, "msg": msg})
		return
	}
	c.JSON(200, gin.H{"code": 200, "data": gin.H{"id": bidProjectID}})
}

// CreateBidProjectFromBlueprint 按解析项目最新蓝图一键创建投标书项目（含富规格表无损复制）。
func (s *Service) CreateBidProjectFromBlueprint(ctx context.Context, projectID, userID int64) (int64, int, string) {
	p, err := s.repo.Project(ctx, projectID, userID)
	if err != nil {
		return 0, 404, "项目不存在"
	}
	var bidProjectID int64
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var generation model.BidAnalysisV3BlueprintGeneration
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("project_id=? AND run_id=? AND status<>'invalidated'", projectID, p.CurrentRunID).
			Order("id DESC").
			First(&generation).Error; err != nil {
			return err
		}
		if generation.Status != "succeeded" {
			return errBlueprintNotReady
		}
		if generation.AssociatedBidProjectID > 0 {
			bidProjectID = generation.AssociatedBidProjectID
			return nil
		}
		var nodes []*model.BidAnalysisV3Blueprint
		if err := tx.Where("blueprint_generation_id=? AND suggestion_status<>'removed'", generation.ID).Order("sort_order,id").Find(&nodes).Error; err != nil {
			return err
		}
		if len(nodes) == 0 {
			return errBlueprintEmpty
		}
		var nodeSpecs []*model.BidBlueprintNodeSpec
		_ = tx.Where("blueprint_generation_id=?", generation.ID).Find(&nodeSpecs).Error
		specByNodeID := make(map[int64]*model.BidBlueprintNodeSpec, len(nodeSpecs))
		for _, sp := range nodeSpecs {
			specByNodeID[sp.NodeID] = sp
		}

		nodes = normalizeBlueprintNodesForOutline(nodes)
		documentTitle := p.Name
		for _, node := range nodes {
			if node.ParentID == 0 && strings.TrimSpace(node.Title) != "" {
				documentTitle = strings.TrimSpace(node.Title)
				break
			}
		}
		generationID := generation.ID
		project := &model.BidGenProject{
			Name: documentTitle, CreateType: "analysis", TenderProjectID: p.ID,
			BlueprintGenerationID: &generationID, Status: "outline_review",
			SourceFileBucket: p.NormalizedPdfBucket, SourceFileName: p.SourceFileName,
			SourceFileObject: p.NormalizedPdfObject, SourceFileURL: p.NormalizedPdfObject,
			UserID: p.UserID, UserTeamID: p.UserTeamID, UserCompanyID: p.UserCompanyID, Progress: 100,
		}
		if err := tx.Create(project).Error; err != nil {
			return err
		}
		bidProjectID = project.ID
		idMap := map[int64]int64{}
		outlineNodes := make([]*model.BidGenOutline, 0, len(nodes))
		for _, node := range nodes {
			source := map[bool]string{true: "user", false: "ai"}[node.IsUserAdded]
			if node.ParentID == 0 && node.NodeSource == "system_root" {
				source = "system_root"
			}
			outline := &model.BidGenOutline{
				ProjectID: project.ID, ParentID: idMap[node.ParentID], Level: node.Level,
				SortOrder: node.SortOrder, Title: node.Title,
				ClauseIds: defaultJSONArray(node.ClauseIdsJSON), MaterialIds: defaultJSONArray(node.MaterialIdsJSON),
				GenStatus: "pending", Source: source,
				IsRequiredFile: node.IsRequiredFile, IsAiSuggested: node.IsAiSuggested,
			}
			if err := tx.Create(outline).Error; err != nil {
				return err
			}
			idMap[node.ID] = outline.ID
			outlineNodes = append(outlineNodes, outline)

			if sp := specByNodeID[node.ID]; sp != nil {
				outlineSpec := &model.BidGenOutlineSpec{
					OutlineID:             outline.ID,
					ProjectID:             project.ID,
					ChapterType:           sp.ChapterType,
					ScoringRefsJSON:       sp.ScoringRefsJSON,
					ScoreWeight:           sp.ScoreWeight,
					RequiredMaterialsJSON: sp.RequiredMaterialsJSON,
					FormatTemplateText:    sp.FormatTemplateText,
					WritingGuidance:       sp.WritingGuidance,
					SuggestedWords:        sp.SuggestedWords,
					TenderBlockRefsJSON:   sp.TenderBlockRefsJSON,
				}
				if err := tx.Create(outlineSpec).Error; err != nil {
					return err
				}
			}
		}
		var summary model.BidAnalysisV3Summary
		if err := tx.Where("run_id=?", p.CurrentRunID).First(&summary).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var fields []*model.BidAnalysisV3Field
		if err := tx.Where("project_id=?", projectID).Find(&fields).Error; err != nil {
			return err
		}
		var fieldValues []*model.BidAnalysisV3FieldValue
		if err := tx.Where("project_id=? AND (run_id=? OR origin='user') AND value_status IN ('active','suggestion')", projectID, p.CurrentRunID).Find(&fieldValues).Error; err != nil {
			return err
		}
		valueIDs := make([]int64, 0, len(fieldValues))
		for _, value := range fieldValues {
			valueIDs = append(valueIDs, value.ID)
		}
		var fieldEvidences []*model.BidAnalysisV3FieldValueEvidence
		if len(valueIDs) > 0 {
			if err := tx.Where("field_value_id IN ?", valueIDs).Order("field_value_id,sort_order").Find(&fieldEvidences).Error; err != nil {
				return err
			}
		}
		var clauses []*model.BidAnalysisV3Clause
		if err := tx.Where("run_id=?", p.CurrentRunID).Find(&clauses).Error; err != nil {
			return err
		}
		var clauseEvidences []*model.BidAnalysisV3ClauseEvidence
		if err := tx.Where("run_id=?", p.CurrentRunID).Order("clause_id,sort_order").Find(&clauseEvidences).Error; err != nil {
			return err
		}
		snapshot, err := json.Marshal(map[string]any{
			"analysis_project": p, "parse_run_id": p.CurrentRunID,
			"blueprint_generation": generation, "blueprint": nodes, "blueprint_specs": nodeSpecs,
			"summary": json.RawMessage(defaultJSON(summary.SummaryJSON)),
			"fields": fields, "field_values": fieldValues, "field_evidences": fieldEvidences,
			"clauses": clauses, "clause_evidences": clauseEvidences,
		})
		if err != nil {
			return err
		}
		if err := tx.Create(&model.BidGenSourceSnapshot{BidProjectID: project.ID, AnalysisProjectID: projectID, ParseRunID: p.CurrentRunID, BlueprintGenerationID: generation.ID, SnapshotJSON: string(snapshot)}).Error; err != nil {
			return err
		}
		docJSON, err := biddoc.BuildOutlineDocument(outlineNodes)
		if err != nil {
			return err
		}
		if err := tx.Create(&model.BidGenDocContent{ProjectID: project.ID, DocJSON: docJSON}).Error; err != nil {
			return err
		}
		return tx.Model(&generation).Updates(map[string]any{"associated_bid_project_id": project.ID}).Error
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, 409, "尚未生成标书蓝图，请先在招标解析详情页的“标书蓝图”标签页生成蓝图"
		}
		if errors.Is(err, errBlueprintNotReady) || errors.Is(err, errBlueprintEmpty) {
			return 0, 409, err.Error()
		}
		s.logger.Errorw("从标书蓝图创建投标书失败", "project_id", projectID, "err", err)
		return 0, 500, "创建投标书失败，请稍后重试"
	}
	return bidProjectID, 200, ""
}

// normalizeBlueprintNodesForOutline 蓝图平移前的后处理（与 bidgen 平移路径一致）：
// 按树序（父先于子、同级按 sort_order）重排，并规范化标题编号
// （level=1 文档标题根不编号，level=2 起为“第一章/1.1/1.1.1…”），幂等、兼容存量旧蓝图。
func normalizeBlueprintNodesForOutline(nodes []*model.BidAnalysisV3Blueprint) []*model.BidAnalysisV3Blueprint {
	if len(nodes) == 0 {
		return nodes
	}
	byParent := make(map[int64][]*model.BidAnalysisV3Blueprint, len(nodes))
	var roots []*model.BidAnalysisV3Blueprint
	for _, n := range nodes {
		if n.ParentID == 0 {
			roots = append(roots, n)
		} else {
			byParent[n.ParentID] = append(byParent[n.ParentID], n)
		}
	}
	bySort := func(list []*model.BidAnalysisV3Blueprint) {
		sort.SliceStable(list, func(i, j int) bool { return list[i].SortOrder < list[j].SortOrder })
	}
	bySort(roots)
	for _, list := range byParent {
		bySort(list)
	}
	ordered := make([]*model.BidAnalysisV3Blueprint, 0, len(nodes))
	var walk func(n *model.BidAnalysisV3Blueprint)
	walk = func(n *model.BidAnalysisV3Blueprint) {
		ordered = append(ordered, n)
		for _, child := range byParent[n.ID] {
			walk(child)
		}
	}
	for _, root := range roots {
		walk(root)
	}
	items := make([]bidparse.OutlineItem, len(ordered))
	for i, n := range ordered {
		items[i] = bidparse.OutlineItem{Title: n.Title, Level: n.Level}
	}
	items = bidparse.NormalizeBlueprintTitles(items)
	for i, n := range ordered {
		n.Title = items[i].Title
	}
	return ordered
}

func defaultJSONArray(value string) string {
	if json.Valid([]byte(value)) && strings.HasPrefix(strings.TrimSpace(value), "[") {
		return value
	}
	return "[]"
}

func (s *Service) ClearBlueprintBidAssociation(ctx context.Context, bidProjectID, generationID int64) error {
	if generationID <= 0 {
		return nil
	}
	return s.repo.DB().WithContext(ctx).Model(&model.BidAnalysisV3BlueprintGeneration{}).Where("id=? AND associated_bid_project_id=?", generationID, bidProjectID).Update("associated_bid_project_id", 0).Error
}
