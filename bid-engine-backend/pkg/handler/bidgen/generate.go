package bidgen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/entity"
	materialHandler "bid-engine/pkg/handler/material"
	"bid-engine/pkg/repo/agentclient"
	bidgenRepo "bid-engine/pkg/repo/bidgen"
	repoLLM "bid-engine/pkg/repo/llm"
	"bid-engine/pkg/repo/taskqueue"
	"bid-engine/pkg/service/biddoc"
)

const (
	genCancelKeyPrefix = "cancel_gen:"

	// 章节生成模式：write-撰写 / rewrite-重写 / expand-扩写 / condense-缩写
	GenModeWrite    = "write"
	GenModeRewrite  = "rewrite"
	GenModeExpand   = "expand"
	GenModeCondense = "condense"
)

// ===== SSE 事件数据 =====

type sseChapterStart struct {
	OutlineID int64  `json:"outlineId"`
	Title     string `json:"title"`
}

type sseChapterStage struct {
	OutlineID int64  `json:"outlineId"`
	Stage     string `json:"stage"`
	Revision  int    `json:"revision,omitempty"`
	Message   string `json:"message,omitempty"`
}

type sseChapterReset struct {
	OutlineID int64  `json:"outlineId"`
	Reason    string `json:"reason"`
	Revision  int    `json:"revision,omitempty"`
}

type sseAgentTrace struct {
	TaskID       int64           `json:"taskId"`
	OutlineID    int64           `json:"outlineId"`
	ChapterTitle string          `json:"chapterTitle"`
	StepKey      string          `json:"stepKey"`
	Node         string          `json:"node"`
	ToolName     string          `json:"toolName,omitempty"`
	Title        string          `json:"title"`
	Status       string          `json:"status"`
	Detail       json.RawMessage `json:"detail,omitempty"`
	UpdatedAt    int64           `json:"updatedAt,omitempty"`
}

type sseDelta struct {
	OutlineID int64  `json:"outlineId"`
	Text      string `json:"text"`
}

type sseChapterDone struct {
	OutlineID int64           `json:"outlineId"`
	JSON      json.RawMessage `json:"json"`
}

type sseChapterError struct {
	OutlineID int64  `json:"outlineId"`
	Msg       string `json:"msg"`
}

// sseProgress 生成进度推送：current/total/pct 为项目级章节完成度（与列表卡片、状态轮询同一口径），
// taskCurrent/taskTotal 为本轮任务范围内的完成数，仅作辅助展示。
type sseProgress struct {
	Current     int `json:"current"`
	Total       int `json:"total"`
	Pct         int `json:"pct"`
	TaskCurrent int `json:"taskCurrent"`
	TaskTotal   int `json:"taskTotal"`
}

type sseError struct {
	Msg  string `json:"msg"`
	Code int32  `json:"code,omitempty"`
}

// GenerateFull 创建整篇后台生成任务。
func (s *svcImpl) GenerateFull(c *gin.Context) {
	var req entity.BidGenGenerateReq
	if err := c.ShouldBindJSON(&req); err != nil || req.ProjectID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "projectId 不能为空"})
		return
	}
	req.OutlineIDs = nil // 整篇
	s.runGenerate(c, &req)
}

// GenerateChapter 创建指定章节后台生成任务。
func (s *svcImpl) GenerateChapter(c *gin.Context) {
	var req entity.BidGenGenerateReq
	if err := c.ShouldBindJSON(&req); err != nil || req.ProjectID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "projectId 不能为空"})
		return
	}
	if len(req.OutlineIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "请至少选择一个章节"})
		return
	}
	s.runGenerate(c, &req)
}

// runGenerate 校验请求并创建可恢复后台任务；整篇编排与生成由 bid-agent LangGraph 父子图执行。
func (s *svcImpl) runGenerate(c *gin.Context, req *entity.BidGenGenerateReq) {
	userID := entity.GetUserIDFromCtx(c)
	length := req.Length
	if length == "" {
		length = LengthStandard
	}
	if length != LengthDraft && length != LengthConcise && length != LengthStandard && length != LengthDetailed {
		length = LengthStandard
	}
	mode := req.Mode
	if mode == "" {
		mode = GenModeWrite
	}
	switch mode {
	case GenModeWrite, GenModeRewrite, GenModeExpand, GenModeCondense:
	default:
		mode = GenModeWrite
	}
	if mode != GenModeWrite && len(req.OutlineIDs) != 1 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "重写/扩写/缩写仅支持单个章节"})
		return
	}
	if len([]rune(req.Instruction)) > 5000 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "补充要求不能超过 5000 字"})
		return
	}

	// 1. LLM 配置检查
	if err := s.llm.LlmConfigAvailable(repoLLM.WithUserID(c.Request.Context(), userID), repoLLM.ModuleBidGeneration); err != nil {
		s.logger.Warnw("标书生成前置 LLM 配置检查失败", "userID", userID, "err", err)
		code, msg := repoLLM.LLMErrorMeta(err)
		c.JSON(http.StatusBadRequest, gin.H{"code": code, "msg": msg})
		return
	}

	// 2. 加载项目
	proj, err := s.repo.GetProjectForUser(c, userID, req.ProjectID)
	if err != nil || proj == nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "项目不存在"})
		return
	}
	if proj.Status == ProjectStatusGenerating {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "项目正在生成中，请勿重复操作"})
		return
	}
	if proj.Status == ProjectStatusParsing {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "项目仍在解析中，请稍后再试"})
		return
	}
	if proj.Status == ProjectStatusOutlineReview {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "请先确认大纲，再生成正文"})
		return
	}

	// 3. 目标章节列表与正文结构在入队前固化，保证后台任务输入稳定。
	outlineNodes, err := s.repo.GetOutlineByProjectID(c, proj.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "加载大纲失败，请重试"})
		return
	}
	orderedOutline, err := biddoc.OrderOutlineTree(outlineNodes)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "大纲结构异常: " + err.Error()})
		return
	}
	if _, err := s.ensureDocumentAnchors(c, proj.ID, orderedOutline); err != nil {
		s.logger.Warnw("生成前正文结构校验失败", "project_id", proj.ID, "err", err)
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "正文结构异常，请重新加载并确认大纲"})
		return
	}
	targets := s.selectTargets(orderedOutline, req.OutlineIDs, mode == GenModeWrite)
	if len(targets) == 0 {
		if len(req.OutlineIDs) > 0 {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "目录根节点无需生成正文"})
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "没有待生成的章节（已完成章节不会重复生成）"})
		}
		return
	}
	if mode != GenModeWrite {
		doc, _ := s.repo.GetDocContent(c, proj.ID)
		for _, t := range targets {
			hasBody := false
			if doc != nil && strings.TrimSpace(doc.DocJSON) != "" {
				hasBody = strings.TrimSpace(extractChapterBodyTextFromDoc(doc.DocJSON, t.ID)) != ""
			}
			if !hasBody {
				cc, err := s.repo.GetChapterContent(c, proj.ID, t.ID)
				hasBody = err == nil && cc != nil && strings.TrimSpace(cc.ContentJSON) != ""
			}
			if !hasBody {
				c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "该章节暂无正文内容，请先使用“生成本章”或手动撰写"})
				return
			}
		}
	}

	// 4. 数据库事务创建业务任务并锁定项目。
	task := &model.BidGenTask{
		ProjectID:   proj.ID,
		TaskType:    TaskTypeFull,
		OutlineIds:  marshalIDs(targetIDs(targets)),
		Status:      "pending",
		TotalCount:  int32(len(targets)),
		UserID:      userID,
		LengthTier:  length,
		GenMode:     mode,
		Instruction: strings.TrimSpace(req.Instruction),
	}
	if len(req.OutlineIDs) > 0 {
		task.TaskType = TaskTypeChapter
	}
	if err := s.repo.CreateGenerationTask(c, userID, task); err != nil {
		if errors.Is(err, bidgenRepo.ErrGenerationActive) {
			c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "该项目已有生成任务正在执行"})
			return
		}
		if errors.Is(err, bidgenRepo.ErrTaskNotRunnable) {
			c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "当前项目状态不可生成正文"})
			return
		}
		s.logger.Errorw("创建标书生成任务失败", "project_id", proj.ID, "err", err)
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "创建生成任务失败，请重试"})
		return
	}

	// 持久化任务级生成选项（暗标模式、自定义违禁词、精写 HITL 开关）
	s.saveTaskGenOptions(c.Request.Context(), task.ID, taskGenOptions{
		IsAnonymous:    req.IsAnonymous,
		ForbiddenTerms: req.ForbiddenTerms,
		EnableSpecHitl: req.EnableSpecHitl,
	})

	// 5. 使用确定性队列ID原子入队；对账器可安全重试该步骤。
	queueID := fmt.Sprintf("bid_gen_generate_%d", task.ID)
	if err := s.repo.UpdateTaskFields(c, task.ID, map[string]interface{}{"queue_task_id": queueID}); err != nil {
		s.failGenerationTask(context.Background(), task, "绑定生成队列任务失败")
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "启动生成任务失败，请重试"})
		return
	}
	task.QueueTaskID = &queueID
	_, err = s.taskqueueRepo.Enqueue(c, "bid_gen_generate", GenerateTaskPayload{BidTaskID: task.ID}, taskqueue.EnqueueOpts{
		TaskID: queueID, ProjectID: task.ProjectID, UserID: task.UserID,
	})
	if err != nil {
		s.logger.Errorw("标书生成任务入队失败", "project_id", task.ProjectID, "task_id", task.ID, "err", err)
		s.failGenerationTask(context.Background(), task, "生成任务入队失败")
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "生成任务入队失败，请重试"})
		return
	}
	_, _ = s.publishGenerationEvent(c, task.ID, "task_state", taskResponse(task))
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": taskResponse(task)})
}

// ResumeGenerateSpec 提交单章 spec_gate 人工确认结果，非阻塞唤醒后台 Worker 续写同一 SSE 流。
// POST /zb/file-gen/generate/resume
func (s *svcImpl) ResumeGenerateSpec(c *gin.Context) {
	var req entity.BidGenResumeSpecReq
	if err := c.ShouldBindJSON(&req); err != nil || req.ProjectID <= 0 || req.TaskID <= 0 || req.OutlineID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "projectId、taskId 和 outlineId 不能为空"})
		return
	}
	if len([]rune(req.ExtraInstruction)) > 2000 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "补充写作指令不能超过 2000 字"})
		return
	}
	userID := entity.GetUserIDFromCtx(c)
	task, err := s.repo.GetTaskForUser(c, userID, req.TaskID)
	if err != nil || task == nil || task.ProjectID != req.ProjectID {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "生成任务不存在"})
		return
	}
	if task.Status != "awaiting_approval" {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "当前任务不在等待确认状态，请刷新查看最新进度"})
		return
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != "recheck_materials" {
		action = "resolve"
	}
	// 用户在外部素材库页面补传后点击“素材库已更新，重新检索”：先同步刷新该用户向量索引，确保最新素材立即可命中
	if action == "recheck_materials" {
		var companyID int32
		if cid, exists := c.Get("company_id"); exists {
			if v, ok := cid.(int32); ok {
				companyID = v
			}
		}
		if syncErr := materialHandler.GetInstance().SyncUserMaterialsNow(c.Request.Context(), companyID, userID); syncErr != nil {
			s.logger.Warnw("重新检测素材前同步向量索引失败，将使用已有索引继续检索", "user_id", userID, "task_id", task.ID, "err", syncErr)
		}
	}

	approved := true
	if req.Approved != nil {
		approved = *req.Approved
	}
	resumePayload := taskResumePayload{
		OutlineID:           req.OutlineID,
		ThreadID:            strings.TrimSpace(req.ThreadID),
		Action:              action,
		Approved:            approved,
		Points:              req.Points,
		SelectedMaterialIDs: req.SelectedMaterialIDs,
		SelectedMaterials:   req.SelectedMaterials,
		GapResolutions:      req.GapResolutions,
		AutoPlaceholderAll:  req.AutoPlaceholderAll,
		ExtraInstruction:    strings.TrimSpace(req.ExtraInstruction),
	}
	if err := s.saveResumePayload(c.Request.Context(), task.ID, resumePayload); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "保存确认结果失败，请重试"})
		return
	}

	queueID := fmt.Sprintf("bid_gen_resume_%d_%d", task.ID, time.Now().UnixNano())
	updated, err := s.repo.UpdateTaskFieldsIfStatus(c, task.ID, []string{"awaiting_approval"}, map[string]interface{}{
		"status":        "pending",
		"queue_task_id": queueID,
		"heartbeat_at":  nil,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "更新任务状态失败，请重试"})
		return
	}
	if !updated {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "该章节确认已被提交，正在继续生成"})
		return
	}

	s.clearPendingSpec(c.Request.Context(), task.ID)
	_ = s.repo.UpdateProjectFields(c, task.ProjectID, map[string]interface{}{
		"status": ProjectStatusGenerating, "stage": "generating", "last_error": "",
	})

	_, err = s.taskqueueRepo.Enqueue(c, "bid_gen_generate", GenerateTaskPayload{
		BidTaskID: task.ID,
		IsResume:  true,
	}, taskqueue.EnqueueOpts{
		TaskID: queueID, ProjectID: task.ProjectID, UserID: task.UserID,
	})
	if err != nil {
		// 回滚回 awaiting_approval，允许用户再次提交
		_, _ = s.repo.UpdateTaskFieldsIfStatus(c, task.ID, []string{"pending"}, map[string]interface{}{
			"status": "awaiting_approval",
		})
		s.logger.Errorw("恢复写标任务入队失败", "project_id", task.ProjectID, "task_id", task.ID, "err", err)
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "继续生成入队失败，请重试"})
		return
	}

	_, _ = s.publishGenerationEvent(c, task.ID, "task_state", gin.H{
		"taskId":           task.ID,
		"status":           "running",
		"currentOutlineId": req.OutlineID,
		"progress":         task.Progress,
		"current":          task.CompletedCount,
		"total":            task.TotalCount,
	})
	c.JSON(http.StatusOK, gin.H{"code": 200, "msg": "已确认要点与素材，继续生成正文"})
}

// renderAndSaveAgentChapter 消费 bid-agent 的 chapter_final 事件：
// 执行 renderChapter（Markdown + [[图:Mx]] → ProseMirror JSON）→ mergeChapter → SaveGeneratedChapter 单事务落库，
// 并回写 BidGenMaterialRef、outline.material_ids 与 BidGenChapterSpec。
func (s *svcImpl) renderAndSaveAgentChapter(
	ctx context.Context,
	proj *model.BidGenProject,
	node *model.BidGenOutline,
	ordered []*model.BidGenOutline,
	allScoring []scoringRow,
	targetWords int,
	genMode string,
	isAnonymous bool,
	taskID int64,
	completed, total int,
	finalEvt agentclient.BidGenChapterFinalPayload,
) (json.RawMessage, error) {
	content := strings.TrimSpace(finalEvt.Content)
	if content == "" {
		return nil, permanentGeneration(fmt.Errorf("章节内容为空"))
	}

	doc, err := s.repo.GetDocContent(ctx, proj.ID)
	if err != nil {
		return nil, fmt.Errorf("加载主文档失败: %w", err)
	}
	if doc == nil || strings.TrimSpace(doc.DocJSON) == "" {
		return nil, fmt.Errorf("主文档内容为空")
	}

	ev := buildChapterEvidenceFromAgent(allScoring, finalEvt.ScoringRefs, finalEvt.Materials, finalEvt.Placeholders...)
	chapterNo := chapterOrdinal(ordered, node)

	var existingImages []pmNode
	if !isAnonymous && genMode != GenModeWrite {
		existingImages = extractImageNodesFromDoc(doc.DocJSON, node.ID)
		if len(existingImages) == 0 {
			if cc, err := s.repo.GetChapterContent(ctx, proj.ID, node.ID); err == nil && cc != nil && cc.ContentJSON != "" {
				existingImages = extractImageNodes(cc.ContentJSON)
			}
		}
	}

	// 严格受控：只对 bid-agent 明确指派给本章首次插图的 must_place_figure_refs 做受控补位，
	// 彻底废除“把召回到的全部带图素材塞进 pendingRefs 章末强插”的旧逻辑！
	var pendingRefs []string
	if !isAnonymous && genMode == GenModeWrite && len(finalEvt.MustPlaceFigureRefs) > 0 {
		pendingRefs = append(pendingRefs, finalEvt.MustPlaceFigureRefs...)
	}

	var chapterNodes []pmNode
	var figures []chapterFigure
	if genMode == GenModeWrite {
		chapterNodes, figures = renderChapterWithGapOptions(content, ev, chapterNo, pendingRefs, finalEvt.AlreadyPlacedRefs, !isAnonymous)
	} else {
		// 非暗标模式下重写/扩写/缩写支持新补检素材的 [[图:Mx]] 占位符，同时不丢失原有证明图片
		chapterNodes, figures = renderChapterWithGapOptions(content, ev, chapterNo, nil, finalEvt.AlreadyPlacedRefs, !isAnonymous)
		if !isAnonymous && len(figures) == 0 && len(existingImages) > 0 {
			chapterNodes = append(chapterNodes, existingImages...)
		}
	}
	if len(chapterNodes) == 0 {
		chapterNodes = []pmNode{paragraphNode()}
	}

	segment := []pmNode{headingNode(int(node.Level), node.ID, node.Title)}
	segment = append(segment, chapterNodes...)
	segJSON, err := json.Marshal(segment)
	if err != nil {
		return nil, fmt.Errorf("序列化章节正文: %w", err)
	}

	cc := &model.BidGenChapterContent{
		ProjectID:   proj.ID,
		OutlineID:   node.ID,
		ContentJSON: string(segJSON),
		WordCount:   int32(len([]rune(content))),
		Source:      "ai",
		GenTaskID:   taskID,
	}
	newDoc, err := mergeChapter(doc.DocJSON, segment)
	if err != nil {
		return nil, permanentGeneration(fmt.Errorf("正文结构异常，合并章节失败: %w", err))
	}
	if err := s.repo.SaveGeneratedChapter(ctx, cc, &model.BidGenDocContent{
		ProjectID: proj.ID,
		DocJSON:   newDoc,
		DocHTML:   doc.DocHTML,
	}, taskID, int32(completed), int32(progressPct(completed, total))); err != nil {
		return nil, err
	}

	s.persistAgentChapterEvidence(ctx, proj, node, targetWords, finalEvt, ev, figures, taskID)
	return segJSON, nil
}

// persistAgentChapterEvidence 尽力而为落库新写作规格、语义级评分覆盖与素材引用记录。
func (s *svcImpl) persistAgentChapterEvidence(
	ctx context.Context,
	proj *model.BidGenProject,
	node *model.BidGenOutline,
	targetWords int,
	finalEvt agentclient.BidGenChapterFinalPayload,
	ev *chapterEvidence,
	figures []chapterFigure,
	taskID int64,
) {
	if err := s.saveAgentChapterSpec(
		ctx, proj, node.ID, taskID, targetWords,
		finalEvt.Spec, ev.Scoring, figures, finalEvt.Coverage, finalEvt.Model,
	); err != nil {
		s.logger.Warnw("保存章节写作规格失败", "project_id", proj.ID, "outline_id", node.ID, "err", err)
	}

	materialIDs := make([]int64, 0, len(ev.Materials))
	seenID := make(map[int64]bool, len(ev.Materials))
	for _, card := range ev.Materials {
		if card.ID > 0 && !seenID[card.ID] {
			seenID[card.ID] = true
			materialIDs = append(materialIDs, card.ID)
		}
	}
	if len(materialIDs) > 0 {
		if encoded, err := json.Marshal(materialIDs); err == nil {
			if err := s.repo.UpdateOutlineNode(ctx, node.ID, map[string]interface{}{"material_ids": string(encoded)}); err != nil {
				s.logger.Warnw("回写章节素材引用失败", "project_id", proj.ID, "outline_id", node.ID, "err", err)
			}
		}
	}

	if len(ev.Materials) > 0 {
		refs := materialRefRecords(proj, node.ID, ev.Materials, figures)
		if len(refs) == 0 {
			return
		}
		if db := s.repo.DB(); db != nil {
			if err := db.WithContext(ctx).Table(model.TableNameBidGenMaterialRef).
				Where("project_id = ? AND outline_id = ?", proj.ID, node.ID).
				Delete(&model.BidGenMaterialRef{}).Error; err != nil {
				s.logger.Warnw("清理旧素材引用失败", "project_id", proj.ID, "outline_id", node.ID, "err", err)
			}
		}
		if err := s.repo.BatchCreateMaterialRefs(ctx, refs); err != nil {
			s.logger.Warnw("写入素材引用失败", "project_id", proj.ID, "outline_id", node.ID, "err", err)
		}
	}
}

// selectTargets 选择待生成章节：整篇= pending/failed；指定=按传入 ID（无论状态，支持强制重生成）。
func (s *svcImpl) selectTargets(nodes []*model.BidGenOutline, ids []int64, includeDescendants bool) []*model.BidGenOutline {
	selected := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		selected[id] = struct{}{}
	}
	if len(ids) == 0 {
		var targets []*model.BidGenOutline
		for _, n := range nodes {
			if biddoc.IsDocumentRoot(n) {
				continue
			}
			if n.GenStatus == OutlineGenPending || n.GenStatus == OutlineGenFailed {
				targets = append(targets, n)
			}
		}
		return targets
	}
	forceSubtree := false
	if includeDescendants {
		for _, n := range nodes {
			if _, ok := selected[n.ID]; ok && n.GenStatus == OutlineGenSucceeded {
				forceSubtree = true
				break
			}
		}
	}
	var targets []*model.BidGenOutline
	inBranch := make(map[int64]struct{}, len(ids))
	for _, n := range nodes {
		if biddoc.IsDocumentRoot(n) {
			continue
		}
		_, picked := selected[n.ID]
		_, inSelectedBranch := inBranch[n.ParentID]
		if !picked && includeDescendants && inSelectedBranch {
			picked = forceSubtree || n.GenStatus != OutlineGenSucceeded
		}
		if picked {
			targets = append(targets, n)
		}
		if picked || inSelectedBranch {
			inBranch[n.ID] = struct{}{}
		}
	}
	return targets
}

// collectSubtreeIDs 返回 rootID 自身及其全部后代节点 ID（输入为树序节点，父先于子）。
func collectSubtreeIDs(nodes []*model.BidGenOutline, rootID int64) []int64 {
	inSubtree := map[int64]struct{}{rootID: {}}
	ids := make([]int64, 0, 4)
	for _, n := range nodes {
		if _, ok := inSubtree[n.ID]; ok {
			ids = append(ids, n.ID)
			continue
		}
		if _, ok := inSubtree[n.ParentID]; ok {
			inSubtree[n.ID] = struct{}{}
			ids = append(ids, n.ID)
		}
	}
	return ids
}

// directChildTitles 返回直接子章节标题（用于“只写概述”的判定与提示）；始终返回非 nil 切片，避免 JSON 序列化为 null。
func directChildTitles(ordered []*model.BidGenOutline, outlineID int64) []string {
	titles := make([]string, 0)
	for _, node := range ordered {
		if node.ParentID == outlineID {
			titles = append(titles, node.Title)
		}
	}
	return titles
}

// GetAgentTraces 查询标书项目的 Agent 写作思考与工具调用轨迹（支持按 task_id / outline_id 过滤）。
// GET /zb/file-gen/project/traces?project_id=19[&task_id=28][&outline_id=377]
func (s *svcImpl) GetAgentTraces(c *gin.Context) {
	projectID := parseInt64(c.Query("project_id"))
	if projectID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "project_id 不能为空"})
		return
	}
	userID := entity.GetUserIDFromCtx(c)
	proj, err := s.repo.GetProjectForUser(c.Request.Context(), userID, projectID)
	if err != nil || proj == nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "项目不存在"})
		return
	}
	taskID := parseInt64(c.Query("task_id"))
	outlineID := parseInt64(c.Query("outline_id"))
	activeTask, _ := s.repo.GetRunningTask(c.Request.Context(), projectID)
	var activeTaskID int64
	if activeTask != nil {
		activeTaskID = activeTask.ID
		if taskID <= 0 {
			taskID = activeTask.ID
		}
	}
	rows, err := s.repo.ListAgentTraces(c.Request.Context(), projectID, taskID, outlineID, 600)
	if err != nil {
		s.logger.Warnw("查询标书 Agent 轨迹失败", "project_id", projectID, "err", err)
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "加载写作思考过程失败"})
		return
	}
	items := make([]sseAgentTrace, 0, len(rows))
	for _, r := range rows {
		if r == nil {
			continue
		}
		var detail json.RawMessage
		if strings.TrimSpace(r.DetailJSON) != "" && json.Valid([]byte(r.DetailJSON)) {
			detail = json.RawMessage(r.DetailJSON)
		} else {
			detail = json.RawMessage(`{}`)
		}
		statusVal := r.Status
		// 历史任务已结束（非当前活动任务）却残留 running 的轨迹，兜底归一化为 error，避免前端误渲染为“仍在写作”
		if statusVal == "running" && (activeTaskID <= 0 || r.TaskID != activeTaskID) {
			statusVal = "error"
		}
		items = append(items, sseAgentTrace{
			TaskID:       r.TaskID,
			OutlineID:    r.OutlineID,
			ChapterTitle: r.ChapterTitle,
			StepKey:      r.StepKey,
			Node:         r.Node,
			ToolName:     r.ToolName,
			Title:        r.Title,
			Status:       statusVal,
			Detail:       detail,
			UpdatedAt:    r.UpdatedAt.Unix(),
		})
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "data": gin.H{"items": items}})
}

// chapterOrdinal 返回章节所属一级章节的序号（1 起），用于“图 X-Y”“表 X-Y”编号。
func chapterOrdinal(ordered []*model.BidGenOutline, node *model.BidGenOutline) int {
	byID := make(map[int64]*model.BidGenOutline, len(ordered))
	for _, item := range ordered {
		byID[item.ID] = item
	}
	current := node
	for hops := 0; hops < 8 && current != nil && current.ParentID != 0; hops++ {
		parent := byID[current.ParentID]
		if parent == nil || biddoc.IsDocumentRoot(parent) {
			break
		}
		current = parent
	}
	if current == nil {
		return 1
	}
	ordinal := 0
	for _, item := range ordered {
		if biddoc.IsDocumentRoot(item) {
			continue
		}
		if item.Level != current.Level {
			continue
		}
		ordinal++
		if item.ID == current.ID {
			return ordinal
		}
	}
	return 1
}

// resetGeneratingOutlines 生成中断/取消时，将生成中的章节恢复为待生成
func (s *svcImpl) resetGeneratingOutlines(ctx context.Context, projectID int64) {
	nodes, err := s.repo.GetOutlineByProjectID(ctx, projectID)
	if err != nil {
		return
	}
	contents, _ := s.repo.GetChapterContentsByProjectID(ctx, projectID)
	contentByOutline := make(map[int64]bool, len(contents))
	for _, content := range contents {
		contentByOutline[content.OutlineID] = strings.TrimSpace(content.ContentJSON) != ""
	}
	for _, n := range nodes {
		if n.GenStatus == OutlineGenGenerating {
			status := OutlineGenPending
			if contentByOutline[n.ID] {
				status = OutlineGenSucceeded
			}
			_ = s.repo.UpdateOutlineNode(ctx, n.ID, map[string]interface{}{"gen_status": status})
		}
	}
}

// CancelGenerate 取消生成（支持 pending / running / awaiting_approval）
func (s *svcImpl) CancelGenerate(c *gin.Context) {
	var req entity.BidGenCancelReq
	if err := c.ShouldBindJSON(&req); err != nil || req.ProjectID <= 0 || req.TaskID <= 0 {
		c.JSON(400, gin.H{"code": 400, "msg": "projectId 和 taskId 不能为空"})
		return
	}
	userID := entity.GetUserIDFromCtx(c)
	task, err := s.repo.GetTaskForUser(c, userID, req.TaskID)
	if err != nil || task == nil || task.ProjectID != req.ProjectID {
		c.JSON(404, gin.H{"code": 404, "msg": "生成任务不存在"})
		return
	}
	if isGenerationTerminal(task.Status) {
		c.JSON(200, gin.H{"code": 200, "msg": "当前无进行中的生成任务"})
		return
	}
	if task.Status == "cancelling" {
		c.JSON(200, gin.H{"code": 200, "msg": "任务正在停止"})
		return
	}
	prevStatus := task.Status
	now := time.Now()
	updated, err := s.repo.UpdateTaskFieldsIfStatus(c, task.ID, []string{"pending", "running", "awaiting_approval"}, map[string]interface{}{
		"status": "cancelling", "cancel_requested_at": now,
	})
	if err != nil {
		c.JSON(500, gin.H{"code": 500, "msg": "请求取消失败，请重试"})
		return
	}
	if !updated {
		c.JSON(200, gin.H{"code": 200, "msg": "任务已经结束"})
		return
	}
	if err := s.redisSvc.Client().Set(c.Request.Context(), generationCancelKey(task.ProjectID, task.ID), "1", 24*time.Hour).Err(); err != nil {
		_, _ = s.repo.UpdateTaskFieldsIfStatus(c, task.ID, []string{"cancelling"}, map[string]interface{}{
			"status": prevStatus, "cancel_requested_at": nil,
		})
		c.JSON(500, gin.H{"code": 500, "msg": "请求取消失败，请重试"})
		return
	}
	_ = s.redisSvc.Client().Publish(c, generationCancelChannel(task.ID), "cancel").Err()
	_, _ = s.publishGenerationEvent(c, task.ID, "task_state", gin.H{"taskId": task.ID, "status": "cancelling"})
	queueWasPending := prevStatus == "pending" || prevStatus == "awaiting_approval"
	if prevStatus != "awaiting_approval" && task.QueueTaskID != nil && *task.QueueTaskID != "" {
		if queueMeta, queueErr := s.taskqueueRepo.GetTask(c, *task.QueueTaskID); queueErr == nil && queueMeta != nil {
			queueWasPending = queueMeta.Status == taskqueue.TaskStatusPending
		}
	}
	if queueWasPending {
		if task.QueueTaskID != nil && *task.QueueTaskID != "" {
			_ = s.taskqueueRepo.CancelTask(c, *task.QueueTaskID)
		}
		s.finishCancelledGeneration(task.ProjectID, task.ID, int(task.CompletedCount))
		_, _ = s.publishGenerationEvent(c, task.ID, "cancelled", gin.H{"taskId": task.ID})
		c.JSON(200, gin.H{"code": 200, "msg": "已取消生成任务"})
		return
	}
	c.JSON(200, gin.H{"code": 200, "msg": "已请求取消"})
}

// ===== 工具 =====

func isCancelRequested(ctx context.Context, s *svcImpl, projectID, taskID int64) bool {
	v, err := s.redisSvc.Client().Get(ctx, generationCancelKey(projectID, taskID)).Result()
	if err != nil {
		return false
	}
	return v == "1"
}

func generationCancelKey(projectID, taskID int64) string {
	return fmt.Sprintf("%s%d:%d", genCancelKeyPrefix, projectID, taskID)
}

func generationCancelChannel(taskID int64) string {
	return fmt.Sprintf("bidgen:cancel:%d", taskID)
}

func (s *svcImpl) deleteGenerationKey(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.redisSvc.Client().Del(ctx, key).Err(); err != nil {
		s.logger.Warnw("清理标书生成 Redis 键失败", "key", key, "err", err)
	}
}

func (s *svcImpl) finishCancelledGeneration(projectID, taskID int64, completed int) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.resetGeneratingOutlines(ctx, projectID)
	nodes, _ := s.repo.GetOutlineByProjectID(ctx, projectID)
	overallCompleted, overallTotal, overallPct := generationCompletion(nodes)
	taskProgress := 0
	if task, err := s.repo.GetTaskByID(ctx, taskID); err == nil && task != nil {
		taskProgress = progressPct(completed, int(task.TotalCount))
	}
	projectStatus := ProjectStatusDraft
	if overallTotal > 0 && overallCompleted == overallTotal {
		projectStatus = ProjectStatusSucceeded
	}
	if err := s.repo.FinishGeneration(ctx, projectID, map[string]interface{}{
		"status": projectStatus, "stage": "", "progress": overallPct, "last_error": "",
	}, taskID, map[string]interface{}{
		"status": "cancelled", "error_msg": "用户取消", "completed_count": int32(completed),
		"progress": taskProgress, "heartbeat_at": time.Now(), "finished_at": time.Now(),
	}); err != nil {
		s.logger.Errorw("保存生成取消终态失败", "project_id", projectID, "task_id", taskID, "err", err)
	}
	_ = s.repo.FinalizeRunningAgentTraces(ctx, taskID, "cancelled")
	s.clearGenerationPartial(ctx, taskID)
	s.clearPendingSpec(ctx, taskID)
	s.clearResumePayload(ctx, taskID)
	s.deleteGenerationKey(generationCancelKey(projectID, taskID))
}

func (s *svcImpl) failGenerationTask(ctx context.Context, task *model.BidGenTask, msg string) {
	if task == nil {
		return
	}
	s.resetGeneratingOutlines(ctx, task.ProjectID)
	nodes, _ := s.repo.GetOutlineByProjectID(ctx, task.ProjectID)
	_, _, overallPct := generationCompletion(nodes)
	if err := s.repo.FinishGeneration(ctx, task.ProjectID, map[string]interface{}{
		"status": ProjectStatusFailed, "stage": "", "progress": overallPct, "last_error": msg,
	}, task.ID, map[string]interface{}{
		"status": "failed", "error_msg": msg, "finished_at": time.Now(),
	}); err != nil {
		s.logger.Errorw("保存生成失败终态失败", "project_id", task.ProjectID, "task_id", task.ID, "err", err)
	}
	_ = s.repo.FinalizeRunningAgentTraces(ctx, task.ID, "error")
	s.clearGenerationPartial(ctx, task.ID)
	s.clearPendingSpec(ctx, task.ID)
	s.clearResumePayload(ctx, task.ID)
}

// refreshProjectProgress 按唯一口径（非目录根章节中已完成的占比）重算并落库项目进度，返回最新快照。
// 生成期每次章节状态变化都调用，保证列表页卡片、详情页面板、状态轮询看到的是同一个数。
func (s *svcImpl) refreshProjectProgress(ctx context.Context, projectID int64) (completed, total, pct int, ok bool) {
	nodes, err := s.repo.GetOutlineByProjectID(ctx, projectID)
	if err != nil {
		s.logger.Warnw("重算标书生成进度失败", "project_id", projectID, "err", err)
		return 0, 0, 0, false
	}
	completed, total, pct = generationCompletion(nodes)
	if err := s.repo.UpdateProjectFields(ctx, projectID, map[string]interface{}{"progress": pct}); err != nil {
		s.logger.Warnw("落库标书生成进度失败", "project_id", projectID, "err", err)
	}
	return completed, total, pct, true
}

// displayProjectProgress 对外展示的项目进度：解析阶段沿用解析进度，其余阶段一律取章节完成度。
func displayProjectProgress(status string, stored int32, completed, total int64) int32 {
	if status == ProjectStatusParsing {
		return stored
	}
	return int32(progressPct(int(completed), int(total)))
}

// generationCompletion 标书生成项目进度的唯一计算口径：排除目录根节点后，gen_status=succeeded 的章节数 / 章节总数（向下取整，全部完成才为 100）。
func generationCompletion(nodes []*model.BidGenOutline) (completed, total, pct int) {
	for _, node := range nodes {
		if biddoc.IsDocumentRoot(node) {
			continue
		}
		total++
		if node.GenStatus == OutlineGenSucceeded {
			completed++
		}
	}
	return completed, total, progressPct(completed, total)
}

func progressPct(current, total int) int {
	if total <= 0 {
		return 0
	}
	p := current * 100 / total
	if p > 100 {
		return 100
	}
	return p
}

func marshalIDs(ids []int64) string {
	b, _ := json.Marshal(ids)
	return string(b)
}

func targetIDs(nodes []*model.BidGenOutline) []int64 {
	ids := make([]int64, 0, len(nodes))
	for _, n := range nodes {
		ids = append(ids, n.ID)
	}
	return ids
}

func taskResponse(task *model.BidGenTask) entity.BidGenTaskResp {
	if task == nil {
		return entity.BidGenTaskResp{}
	}
	return entity.BidGenTaskResp{
		ID: task.ID, ProjectID: task.ProjectID, TaskType: task.TaskType, Status: task.Status,
		Progress: task.Progress, CurrentOutlineID: task.CurrentOutlineID,
		CompletedCount: task.CompletedCount, TotalCount: task.TotalCount, ErrorMsg: task.ErrorMsg,
		LengthTier: task.LengthTier, GenMode: task.GenMode, AttemptCount: task.AttemptCount,
	}
}

func float64Ptr(v float64) *float64 {
	return &v
}

func setSSEHeaders(c *gin.Context) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
}

func sendSSEEvent(c *gin.Context, event string, data interface{}) {
	b, err := json.Marshal(data)
	if err != nil {
		b = []byte(`{}`)
	}
	_, _ = c.Writer.WriteString("event: " + event + "\n")
	_, _ = c.Writer.WriteString("data: " + string(b) + "\n\n")
	c.Writer.Flush()
}

func sendSSEError(c *gin.Context, msg string) {
	setSSEHeaders(c)
	sendSSEEvent(c, "error", sseError{Msg: msg})
}

// sendSSEErrorWithCode 发送带 LLM 错误码的 SSE error 事件（code 供前端差异化提示）
func sendSSEErrorWithCode(c *gin.Context, code int32, msg string) {
	setSSEHeaders(c)
	sendSSEEvent(c, "error", sseError{Msg: msg, Code: code})
}

// newGinCtx 构造最小 gin.Context（供后台任务调用 material 等依赖 gin.Context 的仓库）
func newGinCtx(ctx context.Context, userID int64) *gin.Context {
	w := httptest.NewRecorder()
	ac, _ := gin.CreateTestContext(w)
	ac.Request, _ = http.NewRequestWithContext(ctx, "POST", "/internal/bidgen", nil)
	if userID > 0 {
		ac.Set("user_id", userID)
	}
	return ac
}
