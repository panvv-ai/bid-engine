package bidgen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	skbcfg "bid-engine/pkg/config"
	"bid-engine/pkg/db/model"
	"bid-engine/pkg/repo/agentclient"
	bidgenRepo "bid-engine/pkg/repo/bidgen"
	repoLLM "bid-engine/pkg/repo/llm"
	"bid-engine/pkg/repo/sysllm"
	"bid-engine/pkg/repo/taskqueue"
	"bid-engine/pkg/service/biddoc"
)

// GenerateTaskPayload 是 Redis 队列与数据库业务任务之间的稳定关联。
type GenerateTaskPayload struct {
	BidTaskID int64 `json:"bid_task_id"`
	IsResume  bool  `json:"is_resume,omitempty"`
}

// GenerationQuotaResolver 为后续会员额度接入保留稳定边界。
type GenerationQuotaResolver interface {
	Limit(ctx context.Context, userID int64) int
}

type configGenerationQuotaResolver struct{}

func (configGenerationQuotaResolver) Limit(_ context.Context, _ int64) int {
	return bidGenConfigInt("bid_generation.default_user_concurrency", 10, 1, 100)
}

type BidGenGenerateTaskHandler struct{ Svc Service }

type permanentGenerationError struct{ err error }

func (e *permanentGenerationError) Error() string      { return e.err.Error() }
func (e *permanentGenerationError) Unwrap() error      { return e.err }
func (e *permanentGenerationError) NonRetryable() bool { return true }

func permanentGeneration(err error) error {
	if err == nil {
		return nil
	}
	return &permanentGenerationError{err: err}
}

func (h *BidGenGenerateTaskHandler) Handle(ctx context.Context, queueTask *taskqueue.Task) error {
	var payload GenerateTaskPayload
	if err := json.Unmarshal([]byte(queueTask.Payload), &payload); err != nil || payload.BidTaskID <= 0 {
		return permanentGeneration(fmt.Errorf("解析标书生成任务失败"))
	}
	s, ok := h.Svc.(*svcImpl)
	if !ok {
		return permanentGeneration(fmt.Errorf("标书生成服务不可用"))
	}
	task, err := s.repo.GetTaskByID(ctx, payload.BidTaskID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return permanentGeneration(fmt.Errorf("标书生成任务不存在"))
		}
		return err
	}
	if isGenerationTerminal(task.Status) {
		return nil
	}
	if task.Status == "cancelling" || isCancelRequested(ctx, s, task.ProjectID, task.ID) {
		s.finishCancelledGeneration(task.ProjectID, task.ID, int(task.CompletedCount))
		_, _ = s.publishGenerationEvent(ctx, task.ID, "cancelled", map[string]any{"taskId": task.ID})
		return taskqueue.Cancelled("用户取消")
	}

	releaseSlot, acquired, err := s.acquireUserGenerationSlot(ctx, task.UserID, queueTask.ID)
	if err != nil {
		return err
	}
	if !acquired {
		_, _ = s.publishGenerationEvent(ctx, task.ID, "task_state", map[string]any{
			"taskId": task.ID, "status": "pending", "message": "等待可用生成槽位",
		})
		return taskqueue.Defer(2*time.Second, "等待用户生成槽位")
	}
	defer releaseSlot()
	releaseExecution, executionAcquired, err := s.acquireGenerationExecutionLock(ctx, task.ProjectID, queueTask.ID, queueTask.VisibilitySec)
	if err != nil {
		return err
	}
	if !executionAcquired {
		return taskqueue.Defer(2*time.Second, "等待同项目生成任务释放")
	}
	defer releaseExecution()

	task, runnable, err := s.repo.ClaimGenerationTask(ctx, task.ID)
	if err != nil {
		if errors.Is(err, bidgenRepo.ErrTaskNotRunnable) {
			return nil
		}
		return err
	}
	if !runnable {
		s.finishCancelledGeneration(task.ProjectID, task.ID, int(task.CompletedCount))
		_, _ = s.publishGenerationEvent(ctx, task.ID, "cancelled", map[string]any{"taskId": task.ID})
		return taskqueue.Cancelled("用户取消")
	}
	_, _ = s.publishGenerationEvent(ctx, task.ID, "task_state", taskResponse(task))

	execCtx, cancel := context.WithCancel(repoLLM.WithUserID(ctx, task.UserID))
	defer cancel()
	watchDone := make(chan struct{})
	go s.watchGenerationCancellation(execCtx, cancel, task.ProjectID, task.ID, watchDone)
	heartbeatDone := make(chan struct{})
	go s.heartbeatGenerationTask(execCtx, task.ID, task.UserID, task.ProjectID, queueTask.ID, queueTask.VisibilitySec, heartbeatDone)

	interrupted, err := s.executeGenerationTask(execCtx, task, payload.IsResume)
	cancel()
	<-watchDone
	<-heartbeatDone
	if err == nil {
		if !interrupted {
			s.deleteGenerationKey(generationCancelKey(task.ProjectID, task.ID))
		}
		return nil
	}
	fresh, _ := s.repo.GetTaskByID(context.Background(), task.ID)
	if (fresh != nil && fresh.Status == "cancelling") || isCancelRequested(context.Background(), s, task.ProjectID, task.ID) {
		completed := int(task.CompletedCount)
		if fresh != nil {
			completed = int(fresh.CompletedCount)
		}
		s.finishCancelledGeneration(task.ProjectID, task.ID, completed)
		_, _ = s.publishGenerationEvent(context.Background(), task.ID, "cancelled", map[string]any{"taskId": task.ID})
		return taskqueue.Cancelled("用户取消")
	}
	if errors.Is(err, context.Canceled) && ctx.Err() != nil {
		err = context.DeadlineExceeded
	}
	msg := generationUserMessage(err)
	if msg == "" {
		msg = "标书生成失败"
	}
	_ = s.repo.UpdateTaskFields(context.Background(), task.ID, map[string]interface{}{"error_msg": msg})
	if isPermanentGenerationError(err) {
		return permanentGeneration(err)
	}

	// 可重试错误保持项目锁定态，当前未提交章节恢复为 pending；下次重试将自动复用 bid-agent Checkpointer 续写。
	s.resetGeneratingOutlines(context.Background(), task.ProjectID)
	_, _, _, _ = s.refreshProjectProgress(context.Background(), task.ProjectID)
	_ = s.repo.UpdateTaskFields(context.Background(), task.ID, map[string]interface{}{
		"status": "pending", "error_msg": msg, "heartbeat_at": nil,
	})
	_ = s.repo.UpdateProjectFields(context.Background(), task.ProjectID, map[string]interface{}{
		"status": ProjectStatusGenerating, "stage": "queued", "last_error": "",
	})
	retryCompleted := task.CompletedCount
	retryTotal := task.TotalCount
	retryProgress := task.Progress
	if fresh != nil {
		retryCompleted = fresh.CompletedCount
		retryTotal = fresh.TotalCount
		retryProgress = fresh.Progress
	}
	_, _ = s.publishGenerationEvent(context.Background(), task.ID, "task_state", map[string]any{
		"taskId":   task.ID,
		"status":   "pending",
		"current":  retryCompleted,
		"total":    retryTotal,
		"progress": retryProgress,
		"message":  "生成服务暂时不可用，正在等待自动断点续写",
	})
	return err
}

func generationUserMessage(err error) string {
	if err == nil {
		return ""
	}
	if repoLLM.IsLLMError(err) || repoLLM.IsProviderRejection(err) {
		return repoLLM.FriendlyMessage(err)
	}
	rawMsg := err.Error()
	if strings.Contains(rawMsg, "Error code: 403") || strings.Contains(rawMsg, "AccessDenied") || strings.Contains(rawMsg, "PermissionDeniedError") || strings.Contains(rawMsg, "IP access denied") {
		return "大模型接口拒绝访问（403），已按梯次间隔自动重试仍未恢复：可能是模型限流、IP 白名单或 API Key 权限问题，请稍后断点续写或检查模型配置"
	}
	if strings.Contains(rawMsg, "Error code: 401") || strings.Contains(rawMsg, "AuthenticationError") || strings.Contains(rawMsg, "InvalidApiKey") {
		return "大模型 API Key 无效或已过期（401），请检查模型配置后重试"
	}
	if strings.Contains(rawMsg, "HTTP 400:") || strings.Contains(rawMsg, "HTTP 422:") {
		return "生成请求参数校验未通过，请查看服务端日志后重试"
	}
	if strings.Contains(rawMsg, "HTTP 409:") {
		return "生成任务状态已变更，请刷新页面查看最新进度"
	}
	var permanent interface{ NonRetryable() bool }
	if errors.As(err, &permanent) && permanent.NonRetryable() {
		message := err.Error()
		for _, safe := range []string{"章节内容为空", "正文结构异常", "生成任务没有有效章节", "标书项目不存在", "未配置", "要点确认"} {
			if strings.Contains(message, safe) {
				return message
			}
		}
		return "生成内容未通过校验，请检查文档结构后重试"
	}
	return "生成服务暂时异常，正在自动断点重试"
}

var _ taskqueue.TaskHandler = (*BidGenGenerateTaskHandler)(nil)

func (s *svcImpl) resolveBidGenAgentConfigs(ctx context.Context, userID int64) (agentclient.LLMConfig, *agentclient.LLMConfig, *agentclient.EmbeddingConfig, error) {
	llmCtx := repoLLM.WithUserID(ctx, userID)
	pCfg := repoLLM.ResolveModuleConfig(llmCtx, repoLLM.ModuleBidGeneration)
	if pCfg == nil {
		return agentclient.LLMConfig{}, nil, nil, permanentGeneration(repoLLM.ErrLLMNotConfigured)
	}
	writerCfg := agentclient.LLMConfig{
		BaseURL:             pCfg.BaseURL,
		APIKey:              pCfg.APIKey,
		Model:               pCfg.Model,
		EndpointPath:        pCfg.EndpointPath,
		ContextWindowTokens: pCfg.ContextWindowTokens,
		MaxOutputTokens:     pCfg.DefaultMaxTokens,
		Temperature:         0.7,
	}

	// 可选：通过环境变量或 conf 覆盖高性价比规划/质检模型；未配置时留 nil，由 bid-agent 平滑回落同一用户模型。
	var plannerCfg *agentclient.LLMConfig
	plannerModel := strings.TrimSpace(firstNonEmptyString(
		os.Getenv("BID_GEN_PLANNER_LLM_MODEL"),
		skbcfg.Get("bid_generation.planner_critic_model"),
	))
	if plannerModel != "" {
		baseURL := firstNonEmptyString(
			os.Getenv("BID_GEN_PLANNER_LLM_BASE_URL"),
			skbcfg.Get("bid_generation.planner_critic_base_url"),
			writerCfg.BaseURL,
		)
		apiKey := firstNonEmptyString(
			os.Getenv("BID_GEN_PLANNER_LLM_API_KEY"),
			skbcfg.Get("bid_generation.planner_critic_api_key"),
			writerCfg.APIKey,
		)
		endpoint := firstNonEmptyString(
			os.Getenv("BID_GEN_PLANNER_LLM_ENDPOINT_PATH"),
			skbcfg.Get("bid_generation.planner_critic_endpoint_path"),
			writerCfg.EndpointPath,
		)
		plannerCfg = &agentclient.LLMConfig{
			BaseURL:             baseURL,
			APIKey:              apiKey,
			Model:               plannerModel,
			EndpointPath:        endpoint,
			ContextWindowTokens: writerCfg.ContextWindowTokens,
			MaxOutputTokens:     4096,
			Temperature:         0.2,
		}
	}

	var embCfg *agentclient.EmbeddingConfig
	if resolvedEmb, _, embErr := sysllm.GetInstance().ResolveEmbedding(ctx); embErr == nil && resolvedEmb != nil && strings.TrimSpace(resolvedEmb.APIKey) != "" {
		embCfg = &agentclient.EmbeddingConfig{
			BaseURL:      resolvedEmb.BaseURL,
			APIKey:       resolvedEmb.APIKey,
			Model:        resolvedEmb.Model,
			EndpointPath: resolvedEmb.EndpointPath,
			Dimensions:   resolvedEmb.Dimensions,
		}
	}
	return writerCfg, plannerCfg, embCfg, nil
}

// executeGenerationTask 驱动 bid-agent LangGraph 父子图执行整篇/单章写标或恢复 spec_gate。
// 返回 interrupted=true 表示任务在 spec_gate 挂起等待人工确认，Worker 应释放槽位等待 /generate/resume。
func (s *svcImpl) executeGenerationTask(ctx context.Context, task *model.BidGenTask, isResume bool) (bool, error) {
	proj, err := s.repo.GetProjectByID(ctx, task.ProjectID)
	if err != nil || proj == nil {
		return false, permanentGeneration(fmt.Errorf("标书项目不存在"))
	}
	outline, err := s.repo.GetOutlineByProjectID(ctx, task.ProjectID)
	if err != nil {
		return false, err
	}
	ordered, err := biddoc.OrderOutlineTree(outline)
	if err != nil {
		return false, permanentGeneration(err)
	}
	ids := unmarshalIDs(task.OutlineIds)
	targets := s.selectTargets(ordered, ids, task.GenMode == GenModeWrite)
	if len(targets) == 0 {
		return false, permanentGeneration(fmt.Errorf("生成任务没有有效章节"))
	}
	if _, err := s.ensureDocumentAnchors(ctx, proj.ID, ordered); err != nil {
		return false, permanentGeneration(fmt.Errorf("正文结构异常: %w", err))
	}

	// 若关联招标解析项目，按需确保 idx_tender_blocks 已同步（不阻断主流程）
	if proj.TenderProjectID > 0 {
		idxCtx, idxCancel := context.WithTimeout(ctx, 45*time.Second)
		if idxErr := s.analysisSvc.EnsureTenderBlocksIndexed(idxCtx, proj.TenderProjectID, proj.UserID); idxErr != nil {
			s.logger.Warnw("写标前确保招标块索引失败，将降级词面/已有索引", "tender_project_id", proj.TenderProjectID, "err", idxErr)
		}
		idxCancel()
	}

	writerCfg, plannerCfg, embCfg, err := s.resolveBidGenAgentConfigs(ctx, task.UserID)
	if err != nil {
		return false, err
	}

	chapterContents, err := s.repo.GetChapterContentsByProjectID(ctx, proj.ID)
	if err != nil {
		return false, err
	}
	contentByOutline := make(map[int64]*model.BidGenChapterContent, len(chapterContents))
	for _, content := range chapterContents {
		contentByOutline[content.OutlineID] = content
	}

	nodeByID := make(map[int64]*model.BidGenOutline, len(ordered))
	for _, n := range ordered {
		nodeByID[n.ID] = n
	}

	completedOutlines := make(map[int64]bool, len(targets))
	completed := 0
	for _, node := range targets {
		content := contentByOutline[node.ID]
		if content != nil && content.GenTaskID == task.ID && node.GenStatus == OutlineGenSucceeded {
			completedOutlines[node.ID] = true
			completed++
		}
	}
	if completed != int(task.CompletedCount) {
		_ = s.repo.UpdateTaskFields(ctx, task.ID, map[string]interface{}{
			"completed_count": int32(completed), "progress": progressPct(completed, len(targets)),
		})
	}

	// 项目级进度唯一口径：每次章节状态变化后重算落库并推送，列表页 / 详情页 / 状态轮询同源
	publishProjectProgress := func() {
		overallDone, overallTotal, overallPct, ok := s.refreshProjectProgress(ctx, proj.ID)
		if !ok {
			return
		}
		_, _ = s.publishGenerationEvent(ctx, task.ID, "progress", sseProgress{
			Current: overallDone, Total: overallTotal, Pct: overallPct,
			TaskCurrent: completed, TaskTotal: len(targets),
		})
	}
	publishProjectProgress()

	opts := s.loadTaskGenOptions(ctx, task.ID)
	isAnonymous, forbiddenTerms := s.resolveAnonymousAndForbiddenTerms(ctx, proj, opts.IsAnonymous, opts.ForbiddenTerms)
	if forbiddenTerms == nil {
		forbiddenTerms = make([]string, 0)
	}

	// 一次性加载本项目大纲富规格表（无 N+1），用于差异化字数分配与写标引擎上下文注入
	specByOutlineID := s.loadOutlineSpecMap(ctx, proj.ID)
	wordTargets := allocateChapterWordsWithSpecs(ordered, specByOutlineID, task.LengthTier)
	allScoring := s.loadScoringRows(ctx, proj)

	// 实时消费 bid-agent SSE 事件并桥接至现有 Redis SSE 流与 MySQL 落库
	var (
		currentOutlineID int64
		currentTitle     string
		deltaBuf         strings.Builder
		pendingDelta     strings.Builder
		lastDeltaFlush   = time.Now()
		failedCount      int
		interrupted      bool
		streamErr        error
	)

	flushDelta := func() {
		if pendingDelta.Len() == 0 || currentOutlineID <= 0 {
			return
		}
		chunk := pendingDelta.String()
		pendingDelta.Reset()
		if err := s.publishGenerationDelta(ctx, task.ID, currentOutlineID, currentTitle, chunk, deltaBuf.String()); err != nil {
			s.logger.Warnw("发布章节生成增量失败", "task_id", task.ID, "outline_id", currentOutlineID, "err", err)
		}
		lastDeltaFlush = time.Now()
	}

	onEvent := func(evt agentclient.SSEEvent) error {
		switch evt.Event {
		case "chapter_start":
			flushDelta()
			var p sseChapterStart
			if json.Unmarshal(evt.Data, &p) != nil || p.OutlineID <= 0 {
				return nil
			}
			currentOutlineID = p.OutlineID
			currentTitle = p.Title
			deltaBuf.Reset()
			pendingDelta.Reset()
			_ = s.repo.UpdateOutlineNode(ctx, p.OutlineID, map[string]interface{}{"gen_status": OutlineGenGenerating})
			_ = s.repo.UpdateTaskFields(ctx, task.ID, map[string]interface{}{
				"status":             "running",
				"current_outline_id": p.OutlineID,
				"completed_count":    int32(completed),
				"progress":           progressPct(completed, len(targets)),
				"heartbeat_at":       time.Now(),
			})
			s.clearGenerationPartial(ctx, task.ID)
			_, _ = s.publishGenerationEvent(ctx, task.ID, "chapter_start", p)
			// 改写/扩写已完成章节时，该章在重写期间不计入完成数，项目进度同步调整
			if task.GenMode != GenModeWrite {
				publishProjectProgress()
			}

		case "chapter_stage":
			var p sseChapterStage
			if json.Unmarshal(evt.Data, &p) != nil {
				return nil
			}
			if p.OutlineID > 0 {
				currentOutlineID = p.OutlineID
				if n := nodeByID[p.OutlineID]; n != nil && currentTitle == "" {
					currentTitle = n.Title
				}
			}
			s.saveGenerationStage(ctx, task.ID, p.OutlineID, currentTitle, p.Stage, p.Message, p.Revision)
			_, _ = s.publishGenerationEvent(ctx, task.ID, "chapter_stage", p)

		case "agent_trace":
			var p sseAgentTrace
			if json.Unmarshal(evt.Data, &p) != nil {
				return nil
			}
			p.TaskID = task.ID
			p.UpdatedAt = time.Now().Unix()
			if p.OutlineID > 0 && p.ChapterTitle == "" {
				if n := nodeByID[p.OutlineID]; n != nil {
					p.ChapterTitle = n.Title
				}
			}
			detailStr := "{}"
			if len(p.Detail) > 0 && json.Valid(p.Detail) {
				detailStr = string(p.Detail)
			} else {
				p.Detail = json.RawMessage(`{}`)
			}
			// 持久化到 bid_gen_agent_trace（尽力而为，不阻断流式写作）
			if err := s.repo.UpsertAgentTrace(ctx, &model.BidGenAgentTrace{
				ProjectID:    proj.ID,
				TaskID:       task.ID,
				OutlineID:    p.OutlineID,
				ChapterTitle: truncateRunes(p.ChapterTitle, 250),
				StepKey:      truncateRunes(p.StepKey, 120),
				Node:         truncateRunes(p.Node, 60),
				ToolName:     truncateRunes(p.ToolName, 60),
				Title:        truncateRunes(p.Title, 250),
				Status:       truncateRunes(p.Status, 30),
				DetailJSON:   detailStr,
			}); err != nil {
				s.logger.Warnw("落库 Agent 推理轨迹失败", "task_id", task.ID, "step_key", p.StepKey, "err", err)
			}
			_, _ = s.publishGenerationEvent(ctx, task.ID, "agent_trace", p)

		case "chapter_reset":
			var p sseChapterReset
			if json.Unmarshal(evt.Data, &p) != nil {
				return nil
			}
			deltaBuf.Reset()
			pendingDelta.Reset()
			s.clearGenerationPartial(ctx, task.ID)
			_, _ = s.publishGenerationEvent(ctx, task.ID, "chapter_reset", p)

		case "delta":
			var p sseDelta
			if json.Unmarshal(evt.Data, &p) != nil || p.Text == "" {
				return nil
			}
			if p.OutlineID > 0 && p.OutlineID != currentOutlineID {
				currentOutlineID = p.OutlineID
				if n := nodeByID[p.OutlineID]; n != nil {
					currentTitle = n.Title
				}
			}
			deltaBuf.WriteString(p.Text)
			pendingDelta.WriteString(p.Text)
			if time.Since(lastDeltaFlush) >= 100*time.Millisecond {
				flushDelta()
			}

		case "spec_approval_required":
			interrupted = true
			s.savePendingSpec(ctx, task.ID, evt.Data)
			var p struct {
				OutlineID int64  `json:"outlineId"`
				Title     string `json:"title"`
			}
			_ = json.Unmarshal(evt.Data, &p)
			if p.OutlineID > 0 {
				currentOutlineID = p.OutlineID
				currentTitle = p.Title
			}
			_ = s.repo.UpdateTaskFields(ctx, task.ID, map[string]interface{}{
				"status":             "awaiting_approval",
				"current_outline_id": currentOutlineID,
				"heartbeat_at":       time.Now(),
			})
			_ = s.repo.UpdateProjectFields(ctx, proj.ID, map[string]interface{}{
				"status": ProjectStatusGenerating, "stage": "awaiting_approval", "last_error": "",
			})
			_, _ = s.publishGenerationRawEvent(ctx, task.ID, "spec_approval_required", string(evt.Data))
			_, _ = s.publishGenerationEvent(ctx, task.ID, "task_state", map[string]any{
				"taskId":           task.ID,
				"status":           "awaiting_approval",
				"currentOutlineId": currentOutlineID,
				"progress":         progressPct(completed, len(targets)),
				"current":          completed,
				"total":            len(targets),
			})

		case "chapter_final":
			flushDelta()
			var p agentclient.BidGenChapterFinalPayload
			if err := json.Unmarshal(evt.Data, &p); err != nil {
				return fmt.Errorf("解析 chapter_final 失败: %w", err)
			}
			node := nodeByID[p.OutlineID]
			if node == nil {
				s.logger.Warnw("chapter_final 对应大纲节点不存在", "project_id", proj.ID, "outline_id", p.OutlineID)
				return nil
			}
			// 幂等去重：checkpoint 续跑时若同一章节已在本任务落库，不重复递增 completed
			nextCompleted := completed
			if !completedOutlines[node.ID] {
				nextCompleted = completed + 1
			}
			segJSON, saveErr := s.renderAndSaveAgentChapter(
				ctx, proj, node, ordered, allScoring, wordTargets[node.ID],
				task.GenMode, isAnonymous, task.ID, nextCompleted, len(targets), p,
			)
			if saveErr != nil {
				return saveErr
			}
			completedOutlines[node.ID] = true
			completed = nextCompleted
			deltaBuf.Reset()
			pendingDelta.Reset()
			s.clearGenerationPartial(ctx, task.ID)
			_, _ = s.publishGenerationEvent(ctx, task.ID, "chapter_done", sseChapterDone{
				OutlineID: node.ID, JSON: segJSON,
			})
			publishProjectProgress()

		case "chapter_error":
			flushDelta()
			var p sseChapterError
			if json.Unmarshal(evt.Data, &p) != nil {
				return nil
			}
			failedCount++
			if p.OutlineID > 0 {
				_ = s.repo.UpdateOutlineNode(ctx, p.OutlineID, map[string]interface{}{"gen_status": OutlineGenFailed})
			}
			// 失败章节不计入进度（此前按“已处理数”计算会让进度在失败时反而上涨）
			_ = s.repo.UpdateTaskFields(ctx, task.ID, map[string]interface{}{
				"current_outline_id": p.OutlineID,
				"completed_count":    int32(completed),
				"progress":           progressPct(completed, len(targets)),
				"heartbeat_at":       time.Now(),
			})
			deltaBuf.Reset()
			pendingDelta.Reset()
			s.clearGenerationPartial(ctx, task.ID)
			_, _ = s.publishGenerationEvent(ctx, task.ID, "chapter_error", p)
			publishProjectProgress()

		case "done":
			flushDelta()
			var p struct {
				Interrupted bool `json:"interrupted"`
			}
			_ = json.Unmarshal(evt.Data, &p)
			if p.Interrupted {
				interrupted = true
			}

		case "error":
			var p struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(evt.Data, &p)
			msg := strings.TrimSpace(p.Message)
			if msg == "" {
				msg = "bid-agent 写标执行异常"
			}
			streamErr = errors.New(msg)
			return streamErr
		}
		return nil
	}

	runViaCheckpoint := !isResume
	if isResume {
		resumeData, loadErr := s.loadResumePayload(ctx, task.ID)
		if loadErr != nil || resumeData == nil {
			// 若此前已完成 spec_gate 恢复并清理了载荷，后续重试优雅退回 /v1/bidgen/run 沿 Checkpointer 续跑
			s.logger.Infow("未找到待恢复的要点确认载荷，回退为 Checkpointer 断点续跑", "project_id", proj.ID, "task_id", task.ID)
			runViaCheckpoint = true
		} else {
			agentMats := make([]agentclient.BidGenMaterialSelector, 0, len(resumeData.SelectedMaterials))
			for _, m := range resumeData.SelectedMaterials {
				if m.MaterialID > 0 {
					agentMats = append(agentMats, agentclient.BidGenMaterialSelector{
						MaterialType: m.MaterialType,
						MaterialID:   m.MaterialID,
					})
				}
			}
			agentGaps := make([]agentclient.BidGenGapResolutionInput, 0, len(resumeData.GapResolutions))
			for _, g := range resumeData.GapResolutions {
				agentGaps = append(agentGaps, agentclient.BidGenGapResolutionInput{
					NeedID:          g.NeedID,
					NeedKey:         g.NeedKey,
					Name:            g.Name,
					Reason:          g.Reason,
					Necessity:       g.Necessity,
					Action:          g.Action,
					MaterialType:    g.MaterialType,
					MaterialID:      g.MaterialID,
					ForcePlaceImage: g.ForcePlaceImage,
				})
			}
			resumeAction := resumeData.Action
			if resumeAction == "" {
				resumeAction = "resolve"
			}
			req := agentclient.BidGenResumeRequest{
				ProjectID:              proj.ID,
				TaskID:                 task.ID,
				OutlineID:              resumeData.OutlineID,
				ThreadID:               resumeData.ThreadID,
				Action:                 resumeAction,
				Approved:               resumeData.Approved,
				Points:                 resumeData.Points,
				SelectedMaterialIDs:    resumeData.SelectedMaterialIDs,
				SelectedMaterials:      agentMats,
				GapResolutions:         agentGaps,
				AutoPlaceholderAll:     resumeData.AutoPlaceholderAll,
				ExtraInstruction:       resumeData.ExtraInstruction,
				WriterLLMConfig:        writerCfg,
				PlannerCriticLLMConfig: plannerCfg,
				EmbeddingConfig:        embCfg,
			}
			err = s.agent.ResumeBidGenStream(ctx, int64(proj.UserCompanyID), proj.UserID, req, onEvent)
			if err == nil {
				s.clearResumePayload(ctx, task.ID)
			}
		}
	}
	if runViaCheckpoint {
		var authoritativeDocJSON string
		if task.GenMode != GenModeWrite {
			if dc, docErr := s.repo.GetDocContent(ctx, proj.ID); docErr == nil && dc != nil {
				authoritativeDocJSON = dc.DocJSON
			}
		}

		allTitles := make([]string, 0, len(ordered))
		for _, item := range ordered {
			if biddoc.IsDocumentRoot(item) {
				continue
			}
			allTitles = append(allTitles, fmt.Sprintf("%s %s", levelPrefix(item.Level), item.Title))
		}

		globalFacts := s.loadGlobalFacts(ctx, proj)
		agentFacts := make([]agentclient.BidGenGlobalFactInput, 0, len(globalFacts))
		for _, f := range globalFacts {
			agentFacts = append(agentFacts, agentclient.BidGenGlobalFactInput{Ref: f.Ref, Name: f.Name, Value: f.Value})
		}
		agentScoring := make([]agentclient.BidGenScoringRowInput, 0, len(allScoring))
		for _, r := range allScoring {
			agentScoring = append(agentScoring, agentclient.BidGenScoringRowInput{
				Ref: r.Ref, Index: r.Index, Item: r.Item, Score: r.Score, Standard: r.Standard, Response: r.Response,
			})
		}

		// 一次性批量查询所有目标章节绑定的招标关键条款（避免 N+1，将蓝图沉淀的 ★/▲ 必响应条款硬注入证据池）
		clauseIDSet := make(map[int64]struct{})
		parsedClauseIDsByNode := make(map[int64][]int64, len(targets))
		for _, node := range targets {
			cids := make([]int64, 0)
			if strings.TrimSpace(node.ClauseIds) != "" {
				_ = json.Unmarshal([]byte(node.ClauseIds), &cids)
			}
			parsedClauseIDsByNode[node.ID] = cids
			for _, cid := range cids {
				if cid > 0 {
					clauseIDSet[cid] = struct{}{}
				}
			}
		}
		clauseByID := make(map[int64]*model.BidAnalysisV3Clause, len(clauseIDSet))
		if len(clauseIDSet) > 0 && s.repo.DB() != nil {
			allClauseIDs := make([]int64, 0, len(clauseIDSet))
			for cid := range clauseIDSet {
				allClauseIDs = append(allClauseIDs, cid)
			}
			var boundClauseRows []*model.BidAnalysisV3Clause
			if err := s.repo.DB().WithContext(ctx).
				Where("id IN ?", allClauseIDs).
				Find(&boundClauseRows).Error; err == nil {
				for _, cr := range boundClauseRows {
					clauseByID[cr.ID] = cr
				}
			}
		}

		agentTargets := make([]agentclient.BidGenOutlineNodeInput, 0, len(targets))
		for _, node := range targets {
			content := contentByOutline[node.ID]
			// 跳过本任务此前已落库的章节（与 bid-agent checkpoint 双保险）
			if content != nil && content.GenTaskID == task.ID && node.GenStatus == OutlineGenSucceeded {
				continue
			}
			existingText := ""
			if task.GenMode != GenModeWrite {
				// 优先从权威主文档 doc_json 抽取当前章节正文，保留用户在编辑器中的手工修改
				if authoritativeDocJSON != "" {
					existingText = extractChapterBodyTextFromDoc(authoritativeDocJSON, node.ID)
				}
				if existingText == "" && content != nil && strings.TrimSpace(content.ContentJSON) != "" {
					existingText = extractChapterBodyText(content.ContentJSON)
				}
			}
			tw := wordTargets[node.ID]
			if tw <= 0 {
				tw = minChapterWords
			}
			clauseIDs := parsedClauseIDsByNode[node.ID]
			if clauseIDs == nil {
				clauseIDs = make([]int64, 0)
			}
			boundClauses := make([]map[string]any, 0, len(clauseIDs))
			for _, cid := range clauseIDs {
				if cr := clauseByID[cid]; cr != nil {
					boundClauses = append(boundClauses, map[string]any{
						"id":         cr.ID,
						"title":      cr.Title,
						"content":    truncateRunes(strings.TrimSpace(cr.Content), 1000),
						"importance": cr.Importance,
					})
				}
			}
			children := directChildTitles(ordered, node.ID)
			if children == nil {
				children = make([]string, 0)
			}

			var (
				chapterType        string
				preboundScoring    []string
				scoreWeight        float64
				formatTemplateText string
				writingGuidance    string
				preboundMaterials  []map[string]any
			)
			if sp := specByOutlineID[node.ID]; sp != nil {
				chapterType = sp.ChapterType
				scoreWeight = sp.ScoreWeight
				formatTemplateText = sp.FormatTemplateText
				writingGuidance = sp.WritingGuidance
				if strings.TrimSpace(sp.ScoringRefsJSON) != "" {
					var srefs []agentclient.BlueprintScoringRef
					if json.Unmarshal([]byte(sp.ScoringRefsJSON), &srefs) == nil {
						for _, sr := range srefs {
							if strings.TrimSpace(sr.ScoreID) != "" {
								preboundScoring = append(preboundScoring, strings.TrimSpace(sr.ScoreID))
							}
						}
					}
				}
				if strings.TrimSpace(sp.RequiredMaterialsJSON) != "" {
					_ = json.Unmarshal([]byte(sp.RequiredMaterialsJSON), &preboundMaterials)
				}
			}

			agentTargets = append(agentTargets, agentclient.BidGenOutlineNodeInput{
				ID:                  node.ID,
				ParentID:            node.ParentID,
				Level:               node.Level,
				Title:               node.Title,
				TargetWords:         tw,
				Children:            children,
				ClauseIDs:           clauseIDs,
				BoundClauses:        boundClauses,
				ExistingContent:     existingText,
				IsRequiredFile:      node.IsRequiredFile,
				ChapterType:         chapterType,
				PreboundScoringRefs: preboundScoring,
				ScoreWeight:         scoreWeight,
				FormatTemplateText:  formatTemplateText,
				WritingGuidance:     writingGuidance,
				PreboundMaterials:   preboundMaterials,
			})
		}

		hasPriorCompleted := false
		for _, item := range ordered {
			if !biddoc.IsDocumentRoot(item) && item.GenStatus == OutlineGenSucceeded {
				hasPriorCompleted = true
				break
			}
		}

		if len(agentTargets) > 0 {
			req := agentclient.BidGenRunRequest{
				ProjectID:              proj.ID,
				TaskID:                 task.ID,
				TenderProjectID:        proj.TenderProjectID,
				ProjectName:            proj.Name,
				GlobalContext:          s.buildGlobalContext(ctx, proj),
				LengthTier:             task.LengthTier,
				GenMode:                task.GenMode,
				Instruction:            task.Instruction,
				IsAnonymous:            isAnonymous,
				CompanyForbiddenTerms:  forbiddenTerms,
				GlobalFacts:            agentFacts,
				AllScoringRows:         agentScoring,
				TargetOutlines:         agentTargets,
				AllTitles:              allTitles,
				EnableSpecHitl:         opts.EnableSpecHitl,
				ReuseClaimsFromProject: task.GenMode != GenModeWrite || hasPriorCompleted,
				WriterLLMConfig:        writerCfg,
				PlannerCriticLLMConfig: plannerCfg,
				EmbeddingConfig:        embCfg,
			}
			err = s.agent.RunBidGenStream(ctx, int64(proj.UserCompanyID), proj.UserID, req, onEvent)
		}
	}

	if err != nil {
		return false, err
	}
	if streamErr != nil {
		return false, streamErr
	}
	if interrupted {
		return true, nil
	}

	if failedCount > 0 {
		msg := fmt.Sprintf("%d 个章节生成失败", failedCount)
		_ = s.repo.UpdateTaskFields(ctx, task.ID, map[string]interface{}{"error_msg": msg})
		return false, permanentGeneration(errors.New(msg))
	}

	freshOutline, err := s.repo.GetOutlineByProjectID(ctx, proj.ID)
	if err != nil {
		return false, err
	}
	overallCompleted, overallTotal, overallPct := generationCompletion(freshOutline)
	projectStatus := ProjectStatusDraft
	if overallTotal > 0 && overallCompleted == overallTotal {
		projectStatus = ProjectStatusSucceeded
	}
	if err := s.repo.FinishGeneration(ctx, proj.ID, map[string]interface{}{
		"status": projectStatus, "stage": "", "progress": overallPct, "last_error": "",
	}, task.ID, map[string]interface{}{
		"status": "succeeded", "progress": 100, "completed_count": int32(len(targets)),
		"heartbeat_at": time.Now(), "finished_at": time.Now(),
	}); err != nil {
		return false, err
	}
	_ = s.repo.FinalizeRunningAgentTraces(ctx, task.ID, "done")
	s.clearPendingSpec(ctx, task.ID)
	s.clearResumePayload(ctx, task.ID)
	_, _ = s.publishGenerationEvent(ctx, task.ID, "done", map[string]any{"taskId": task.ID})
	return false, nil
}

func (s *svcImpl) watchGenerationCancellation(ctx context.Context, cancel context.CancelFunc, projectID, taskID int64, done chan<- struct{}) {
	defer close(done)
	pubsub := s.redisSvc.Client().Subscribe(ctx, generationCancelChannel(taskID))
	defer pubsub.Close()
	messages := pubsub.Channel()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-messages:
			cancel()
			return
		case <-ticker.C:
			if isCancelRequested(ctx, s, projectID, taskID) {
				cancel()
				return
			}
		}
	}
}

func (s *svcImpl) heartbeatGenerationTask(ctx context.Context, taskID, userID, projectID int64, queueTaskID string, visibilitySec int, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			_ = s.repo.UpdateTaskFields(ctx, taskID, map[string]interface{}{"heartbeat_at": now})
			s.renewUserGenerationSlot(ctx, userID, queueTaskID)
			s.renewGenerationExecutionLock(ctx, projectID, queueTaskID, visibilitySec)
		}
	}
}

func (s *svcImpl) acquireGenerationExecutionLock(ctx context.Context, projectID int64, owner string, visibilitySec int) (func(), bool, error) {
	if visibilitySec <= 0 {
		visibilitySec = 21600
	}
	key := fmt.Sprintf("lock:bid_gen_generate:%d", projectID)
	acquired, err := s.redisSvc.Client().SetNX(ctx, key, owner, time.Duration(visibilitySec)*time.Second).Result()
	if err != nil {
		return func() {}, false, err
	}
	release := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = releaseGenerationLockScript.Run(ctx, s.redisSvc.Client(), []string{key}, owner).Err()
	}
	return release, acquired, nil
}

func (s *svcImpl) renewGenerationExecutionLock(ctx context.Context, projectID int64, owner string, visibilitySec int) {
	if visibilitySec <= 0 {
		visibilitySec = 21600
	}
	key := fmt.Sprintf("lock:bid_gen_generate:%d", projectID)
	_ = renewGenerationLockScript.Run(ctx, s.redisSvc.Client(), []string{key}, owner, visibilitySec).Err()
}

var releaseGenerationLockScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("DEL", KEYS[1])
end
return 0
`)

var renewGenerationLockScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("EXPIRE", KEYS[1], ARGV[2])
end
return 0
`)

func (s *svcImpl) acquireUserGenerationSlot(ctx context.Context, userID int64, member string) (func(), bool, error) {
	limit := 10
	if s.quotaResolver != nil {
		limit = s.quotaResolver.Limit(ctx, userID)
	}
	lease := bidGenConfigInt("bid_generation.user_slot_lease_sec", 90, 60, 600)
	now := time.Now().Unix()
	key := fmt.Sprintf("bidgen:user-slots:%d", userID)
	result, err := acquireUserSlotScript.Run(ctx, s.redisSvc.Client(), []string{key}, now, now+int64(lease), limit, member).Int()
	if err != nil {
		return func() {}, false, err
	}
	release := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.redisSvc.Client().ZRem(ctx, key, member).Err()
	}
	return release, result == 1, nil
}

func (s *svcImpl) renewUserGenerationSlot(ctx context.Context, userID int64, member string) {
	lease := bidGenConfigInt("bid_generation.user_slot_lease_sec", 90, 60, 600)
	key := fmt.Sprintf("bidgen:user-slots:%d", userID)
	_ = s.redisSvc.Client().ZAddXX(ctx, key, goredisZ(time.Now().Add(time.Duration(lease)*time.Second), member)).Err()
}

func goredisZ(expiry time.Time, member string) goredis.Z {
	return goredis.Z{Score: float64(expiry.Unix()), Member: member}
}

var acquireUserSlotScript = goredis.NewScript(`
redis.call("ZREMRANGEBYSCORE", KEYS[1], "-inf", ARGV[1])
if redis.call("ZSCORE", KEYS[1], ARGV[4]) then
  redis.call("ZADD", KEYS[1], ARGV[2], ARGV[4])
  return 1
end
if redis.call("ZCARD", KEYS[1]) >= tonumber(ARGV[3]) then
  return 0
end
redis.call("ZADD", KEYS[1], ARGV[2], ARGV[4])
return 1
`)

func isPermanentGenerationError(err error) bool {
	var permanent interface{ NonRetryable() bool }
	if errors.As(err, &permanent) && permanent.NonRetryable() {
		return true
	}
	if err != nil {
		msg := err.Error()
		// bid-agent 参数校验、鉴权/IP 封禁（401/403）、状态冲突（409）属于确定性失败，禁止无意义退避重试导致前端假卡住
		for _, marker := range []string{
			"HTTP 400:", "HTTP 401:", "HTTP 403:", "HTTP 409:", "HTTP 422:",
			"Error code: 401", "Error code: 403", "AccessDenied",
			"PermissionDeniedError", "AuthenticationError", "InvalidApiKey", "IP access denied",
		} {
			if strings.Contains(msg, marker) {
				return true
			}
		}
	}
	return errors.Is(err, repoLLM.ErrLLMNotConfigured) || errors.Is(err, repoLLM.ErrLLMKeyUnauthorized) ||
		errors.Is(err, repoLLM.ErrLLMModelNotFound) || repoLLM.IsProviderRejection(err)
}

func unmarshalIDs(raw string) []int64 {
	var ids []int64
	_ = json.Unmarshal([]byte(raw), &ids)
	return ids
}

func generationQueueTaskID(task *model.BidGenTask) string {
	if task != nil && task.QueueTaskID != nil && strings.TrimSpace(*task.QueueTaskID) != "" {
		return strings.TrimSpace(*task.QueueTaskID)
	}
	if task == nil {
		return ""
	}
	return "bid_gen_generate_" + strconv.FormatInt(task.ID, 10)
}

// HandleGenerationTaskFinal 将队列最终失败同步为数据库业务终态。
func (s *svcImpl) HandleGenerationTaskFinal(ctx context.Context, queueTask *taskqueue.Task, succeeded bool) {
	if succeeded {
		return
	}
	var payload GenerateTaskPayload
	if json.Unmarshal([]byte(queueTask.Payload), &payload) != nil || payload.BidTaskID <= 0 {
		return
	}
	task, err := s.repo.GetTaskByID(ctx, payload.BidTaskID)
	if err != nil || task == nil || isGenerationTerminal(task.Status) || task.Status == "awaiting_approval" {
		return
	}
	if task.Status == "cancelling" || isCancelRequested(ctx, s, task.ProjectID, task.ID) {
		s.finishCancelledGeneration(task.ProjectID, task.ID, int(task.CompletedCount))
		_, _ = s.publishGenerationEvent(ctx, task.ID, "cancelled", map[string]any{"taskId": task.ID})
		return
	}
	msg := strings.TrimSpace(task.ErrorMsg)
	if msg == "" || strings.Contains(msg, "正在自动") {
		msg = "生成任务多次重试后失败"
	}
	s.failGenerationTask(ctx, task, msg)
	_, _ = s.publishGenerationEvent(ctx, task.ID, "error", sseError{Msg: msg})
}

// StartGenerationReconciler 修复数据库活动任务与 Redis 队列之间的短暂不一致。
func (s *svcImpl) StartGenerationReconciler(ctx context.Context) {
	reconcile := func() { s.reconcileGenerationTasks(ctx) }
	reconcile()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reconcile()
		}
	}
}

func (s *svcImpl) reconcileGenerationTasks(ctx context.Context) {
	tasks, err := s.repo.ListActiveGenerationTasks(ctx)
	if err != nil {
		s.logger.Warnw("扫描标书生成活动任务失败", "err", err)
		return
	}
	for _, task := range tasks {
		if task.Status == "awaiting_approval" {
			continue
		}
		if task.Status == "cancelling" && (task.HeartbeatAt == nil || time.Since(*task.HeartbeatAt) > 2*time.Minute) {
			s.finishCancelledGeneration(task.ProjectID, task.ID, int(task.CompletedCount))
			_, _ = s.publishGenerationEvent(ctx, task.ID, "cancelled", map[string]any{"taskId": task.ID})
			continue
		}
		queueID := generationQueueTaskID(task)
		queueMeta, queueErr := s.taskqueueRepo.GetTask(ctx, queueID)
		if queueErr == nil && queueMeta != nil && (queueMeta.Status == taskqueue.TaskStatusPending || queueMeta.Status == taskqueue.TaskStatusProcessing) {
			continue
		}
		if task.Status == "running" && task.HeartbeatAt != nil && time.Since(*task.HeartbeatAt) <= 2*time.Minute {
			continue
		}
		if queueErr == nil && queueMeta != nil {
			queueID = fmt.Sprintf("bid_gen_generate_%d_recover_%d", task.ID, time.Now().Unix())
		}
		_ = s.repo.UpdateTaskFields(ctx, task.ID, map[string]interface{}{
			"queue_task_id": queueID, "status": "pending", "heartbeat_at": nil,
		})
		s.resetGeneratingOutlines(ctx, task.ProjectID)
		if _, err := s.taskqueueRepo.Enqueue(ctx, "bid_gen_generate", GenerateTaskPayload{BidTaskID: task.ID}, taskqueue.EnqueueOpts{
			TaskID: queueID, ProjectID: task.ProjectID, UserID: task.UserID,
		}); err != nil {
			s.logger.Warnw("恢复标书生成任务入队失败", "task_id", task.ID, "err", err)
		}
	}
}
