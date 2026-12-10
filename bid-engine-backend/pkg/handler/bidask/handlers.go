package bidask

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/entity"
	"bid-engine/pkg/handler"
	"bid-engine/pkg/handler/bidanalysisv3"
	"bid-engine/pkg/repo/agentclient"
	repollm "bid-engine/pkg/repo/llm"
)

const (
	llmFeatureBidAsk   = "bid_ask_chat"
	sseStreamTimeout   = 150 * time.Second
	indexEnsureTimeout = 60 * time.Second
)

// ListSessions 查询当前用户的评标/问标会话目录。
// GET /zb/ask/sessions?scope_type=intel|analysis|global&scope_id=123
func (s *svcImpl) ListSessions(c *gin.Context) {
	userID := entity.GetUserIDFromCtx(c)
	if userID <= 0 {
		handler.SendNormalResp(c, entity.ErrCodeNotLogin, "用户未登录", nil)
		return
	}
	scopeType := strings.TrimSpace(c.Query("scope_type"))
	if scopeType != "" && scopeType != "intel" && scopeType != "analysis" && scopeType != "global" {
		handler.SendNormalResp(c, entity.ErrCodeParam, "scope_type 参数非法", nil)
		return
	}
	scopeID, _ := strconv.ParseInt(strings.TrimSpace(c.Query("scope_id")), 10, 64)
	limit, _ := strconv.Atoi(strings.TrimSpace(c.Query("limit")))

	items, err := s.repo.ListSessions(c.Request.Context(), userID, scopeType, scopeID, limit)
	if err != nil {
		s.logger.Warnw("查询问标会话列表失败", "user_id", userID, "err", err)
		handler.SendNormalResp(c, entity.ErrCodeDBRead, "查询会话列表失败", nil)
		return
	}
	handler.SendOKResp(c, gin.H{"items": items})
}

// GetSessionMessages 拉取会话历史消息与挂起中的写操作确认卡片。
// GET /zb/ask/sessions/:sessionId/messages
func (s *svcImpl) GetSessionMessages(c *gin.Context) {
	userID, companyID, ok := extractTenant(c)
	if !ok {
		return
	}
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	if sessionID == "" {
		handler.SendNormalResp(c, entity.ErrCodeParam, "sessionId 不能为空", nil)
		return
	}
	sess, err := s.repo.GetSessionByID(c.Request.Context(), userID, sessionID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			handler.SendNormalResp(c, entity.ErrCodeNotFound, "会话不存在", nil)
			return
		}
		handler.SendNormalResp(c, entity.ErrCodeDBRead, "读取会话失败", nil)
		return
	}
	resp, err := s.agent.GetAskSessionMessages(c.Request.Context(), companyID, userID, sess.SessionID)
	if err != nil {
		s.logger.Warnw("拉取问标会话历史失败", "session_id", sessionID, "err", err)
		handler.SendNormalResp(c, entity.ErrCodeGeneral, "加载对话历史失败："+err.Error(), nil)
		return
	}
	handler.SendOKResp(c, gin.H{
		"session":         sess,
		"messages":        resp.Messages,
		"pending_action":  resp.PendingAction,
		"running_summary": resp.RunningSummary,
	})
}

type chatRequest struct {
	SessionID string `json:"session_id"`
	ScopeType string `json:"scope_type"` // intel / analysis / global
	ScopeID   int64  `json:"scope_id"`
	Message   string `json:"message" binding:"required"`
	Mode      string `json:"mode"` // auto / go_nogo / doc_qa / workspace_action
}

// Chat 评标/问标多轮对话（SSE 流式透传）。
// POST /zb/ask/chat
func (s *svcImpl) Chat(c *gin.Context) {
	userID, companyID, ok := extractTenant(c)
	if !ok {
		return
	}
	var req chatRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Message) == "" {
		handler.SendNormalResp(c, entity.ErrCodeParam, "请输入提问内容", nil)
		return
	}
	req.Message = strings.TrimSpace(req.Message)
	if len([]rune(req.Message)) > 8000 {
		handler.SendNormalResp(c, entity.ErrCodeParam, "单次输入不能超过 8000 个字符", nil)
		return
	}

	req.ScopeType = strings.TrimSpace(req.ScopeType)
	if req.ScopeType == "" {
		req.ScopeType = "global"
	}
	if req.ScopeType != "intel" && req.ScopeType != "analysis" && req.ScopeType != "global" {
		handler.SendNormalResp(c, entity.ErrCodeParam, "scope_type 仅支持 intel / analysis / global", nil)
		return
	}
	req.Mode = strings.TrimSpace(req.Mode)
	if req.Mode == "" {
		req.Mode = "auto"
	}
	if req.Mode != "auto" && req.Mode != "go_nogo" && req.Mode != "doc_qa" && req.Mode != "workspace_action" {
		handler.SendNormalResp(c, entity.ErrCodeParam, "mode 参数非法", nil)
		return
	}

	// 资源归属校验
	if err := s.validateScopeOwnership(c.Request.Context(), userID, req.ScopeType, req.ScopeID); err != nil {
		handler.SendNormalResp(c, entity.ErrCodeNotFound, err.Error(), nil)
		return
	}

	// 校验并解析用户级 LLM 配置（优先 bid_ask，自动回退全局 all）
	llmCfg, err := s.resolveUserLLMConfig(c.Request.Context(), userID)
	if err != nil {
		handler.SendNormalResp(c, entity.ErrCodeParam, err.Error(), nil)
		return
	}
	embCfg := s.resolveOptionalEmbeddingConfig(c.Request.Context())

	// 创建或校验会话记录
	sessionID := strings.TrimSpace(req.SessionID)
	var sess *model.BidAskSession
	if sessionID != "" {
		existing, err := s.repo.GetSessionByID(c.Request.Context(), userID, sessionID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				handler.SendNormalResp(c, entity.ErrCodeNotFound, "会话不存在或无权访问", nil)
				return
			}
			handler.SendNormalResp(c, entity.ErrCodeDBRead, "校验会话失败", nil)
			return
		}
		sess = existing
		// 以会话绑定的作用域为准，防止客户端篡改
		req.ScopeType = sess.ScopeType
		req.ScopeID = sess.ScopeID
		_ = s.repo.TouchSession(c.Request.Context(), userID, sess.SessionID, "")
	} else {
		sessionID = newSessionID()
		title := deriveSessionTitle(req.Message)
		sess = &model.BidAskSession{
			SessionID: sessionID,
			UserID:    userID,
			CompanyID: companyID,
			ScopeType: req.ScopeType,
			ScopeID:   req.ScopeID,
			Title:     title,
		}
		if err := s.repo.CreateSession(c.Request.Context(), sess); err != nil {
			s.logger.Errorw("创建问标会话失败", "user_id", userID, "err", err)
			handler.SendNormalResp(c, entity.ErrCodeDBWrite, "创建会话失败", nil)
			return
		}
	}

	flusher := prepareSSE(c)
	// 先下发会话元信息，便于前端立即记录 session_id 并更新会话列表
	writeSSE(c, flusher, "session", gin.H{
		"session_id": sess.SessionID,
		"title":      sess.Title,
		"scope_type": sess.ScopeType,
		"scope_id":   sess.ScopeID,
	})

	// 若是招标解析详情页的存量项目，首次提问自动检查并按需同步 idx_tender_blocks
	if req.ScopeType == "analysis" && req.ScopeID > 0 {
		status, statusErr := s.agent.GetTenderBlocksStatus(c.Request.Context(), companyID, userID, req.ScopeID)
		if statusErr != nil || status == nil || !status.Indexed {
			writeSSE(c, flusher, "tool_status", gin.H{
				"tool":    "index_sync",
				"status":  "running",
				"message": "首次对本项目问标，正在同步招标书检索索引...",
			})
			syncCtx, syncCancel := context.WithTimeout(c.Request.Context(), indexEnsureTimeout)
			syncErr := bidanalysisv3.GetInstance().EnsureTenderBlocksIndexed(syncCtx, req.ScopeID, userID)
			syncCancel()
			if syncErr != nil {
				s.logger.Warnw("首次问标自动同步招标索引失败", "project_id", req.ScopeID, "err", syncErr)
			} else {
				writeSSE(c, flusher, "tool_status", gin.H{
					"tool":    "index_sync",
					"status":  "done",
					"message": "招标书检索索引已就绪",
				})
			}
		}
	}

	streamCtx, cancel := context.WithTimeout(c.Request.Context(), sseStreamTimeout)
	defer cancel()

	agentReq := agentclient.AskChatRequest{
		SessionID:       sess.SessionID,
		ScopeType:       req.ScopeType,
		ScopeID:         req.ScopeID,
		Message:         req.Message,
		Mode:            req.Mode,
		LLMConfig:       llmCfg,
		EmbeddingConfig: embCfg,
	}

	err = s.agent.AskChatStream(streamCtx, companyID, userID, agentReq, func(evt agentclient.SSEEvent) error {
		writeRawSSE(c, flusher, evt.Event, evt.Data)
		return nil
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		s.logger.Warnw("问标 SSE 流异常", "session_id", sess.SessionID, "err", err)
		writeSSE(c, flusher, "error", gin.H{"message": "对话处理失败：" + err.Error()})
	}
	_ = s.repo.TouchSession(context.Background(), userID, sess.SessionID, "")
}

type resumeRequest struct {
	SessionID  string         `json:"session_id" binding:"required"`
	Approved   bool           `json:"approved"`
	EditedArgs map[string]any `json:"edited_args,omitempty"`
}

// Resume 提交写操作二次确认结果并继续流式输出（SSE）。
// POST /zb/ask/resume
func (s *svcImpl) Resume(c *gin.Context) {
	userID, companyID, ok := extractTenant(c)
	if !ok {
		return
	}
	var req resumeRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.SessionID) == "" {
		handler.SendNormalResp(c, entity.ErrCodeParam, "session_id 不能为空", nil)
		return
	}
	sess, err := s.repo.GetSessionByID(c.Request.Context(), userID, req.SessionID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			handler.SendNormalResp(c, entity.ErrCodeNotFound, "会话不存在", nil)
			return
		}
		handler.SendNormalResp(c, entity.ErrCodeDBRead, "读取会话失败", nil)
		return
	}
	llmCfg, err := s.resolveUserLLMConfig(c.Request.Context(), userID)
	if err != nil {
		handler.SendNormalResp(c, entity.ErrCodeParam, err.Error(), nil)
		return
	}
	embCfg := s.resolveOptionalEmbeddingConfig(c.Request.Context())

	flusher := prepareSSE(c)
	streamCtx, cancel := context.WithTimeout(c.Request.Context(), sseStreamTimeout)
	defer cancel()

	agentReq := agentclient.AskResumeRequest{
		SessionID:       sess.SessionID,
		Approved:        req.Approved,
		EditedArgs:      req.EditedArgs,
		LLMConfig:       llmCfg,
		EmbeddingConfig: embCfg,
	}
	err = s.agent.AskResumeStream(streamCtx, companyID, userID, agentReq, func(evt agentclient.SSEEvent) error {
		writeRawSSE(c, flusher, evt.Event, evt.Data)
		return nil
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		s.logger.Warnw("问标确认恢复 SSE 流异常", "session_id", sess.SessionID, "err", err)
		writeSSE(c, flusher, "error", gin.H{"message": "恢复执行失败：" + err.Error()})
	}
	_ = s.repo.TouchSession(context.Background(), userID, sess.SessionID, "")
}

// DeleteSession 删除会话目录及 agent-postgres Checkpointer 状态。
// DELETE /zb/ask/sessions/:sessionId
func (s *svcImpl) DeleteSession(c *gin.Context) {
	userID, companyID, ok := extractTenant(c)
	if !ok {
		return
	}
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	if sessionID == "" {
		handler.SendNormalResp(c, entity.ErrCodeParam, "sessionId 不能为空", nil)
		return
	}
	affected, err := s.repo.DeleteSession(c.Request.Context(), userID, sessionID)
	if err != nil {
		handler.SendNormalResp(c, entity.ErrCodeDBWrite, "删除会话失败", nil)
		return
	}
	if affected == 0 {
		handler.SendNormalResp(c, entity.ErrCodeNotFound, "会话不存在", nil)
		return
	}
	cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 15*time.Second)
	defer cancel()
	if err := agentclient.RetryBestEffort(cleanCtx, 3, 300*time.Millisecond, func(callCtx context.Context) error {
		return s.agent.DeleteAskSession(callCtx, companyID, userID, sessionID)
	}); err != nil {
		s.logger.Warnw("清理 bid-agent 会话状态失败（已重试）", "session_id", sessionID, "err", err)
	}
	handler.SendOKResp(c, gin.H{"deleted": true, "session_id": sessionID})
}

// ListMemories 查询长期投标偏好与拒投红线。
// GET /zb/ask/memories
func (s *svcImpl) ListMemories(c *gin.Context) {
	userID, companyID, ok := extractTenant(c)
	if !ok {
		return
	}
	items, err := s.agent.ListAskMemories(c.Request.Context(), companyID, userID)
	if err != nil {
		s.logger.Warnw("读取长期投标偏好失败", "user_id", userID, "err", err)
		handler.SendNormalResp(c, entity.ErrCodeGeneral, "读取偏好记忆失败："+err.Error(), nil)
		return
	}
	handler.SendOKResp(c, gin.H{"items": items})
}

// UpsertMemory 新增或更新一条长期投标偏好或拒投红线。
// POST /zb/ask/memories
func (s *svcImpl) UpsertMemory(c *gin.Context) {
	userID, companyID, ok := extractTenant(c)
	if !ok {
		return
	}
	var req agentclient.AskMemoryUpsertRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Content) == "" {
		handler.SendNormalResp(c, entity.ErrCodeParam, "规则内容不能为空", nil)
		return
	}
	if req.Category == "" {
		req.Category = "redline"
	}
	item, err := s.agent.UpsertAskMemory(c.Request.Context(), companyID, userID, req)
	if err != nil {
		handler.SendNormalResp(c, entity.ErrCodeGeneral, "保存偏好记忆失败："+err.Error(), nil)
		return
	}
	handler.SendOKResp(c, gin.H{"item": item})
}

// DeleteMemory 删除一条长期投标偏好。
// DELETE /zb/ask/memories/:key
func (s *svcImpl) DeleteMemory(c *gin.Context) {
	userID, companyID, ok := extractTenant(c)
	if !ok {
		return
	}
	key := strings.TrimSpace(c.Param("key"))
	if key == "" {
		handler.SendNormalResp(c, entity.ErrCodeParam, "记忆标识不能为空", nil)
		return
	}
	if err := s.agent.DeleteAskMemory(c.Request.Context(), companyID, userID, key); err != nil {
		handler.SendNormalResp(c, entity.ErrCodeGeneral, "删除偏好记忆失败："+err.Error(), nil)
		return
	}
	handler.SendOKResp(c, gin.H{"deleted": true, "key": key})
}

// ── 辅助方法 ────────────────────────────────────────────────────

func extractTenant(c *gin.Context) (int64, int64, bool) {
	userID := entity.GetUserIDFromCtx(c)
	if userID <= 0 {
		handler.SendNormalResp(c, entity.ErrCodeNotLogin, "用户未登录", nil)
		return 0, 0, false
	}
	var companyID int64
	if u := entity.GetUserFromCtx(c); u != nil {
		companyID = int64(u.CompanyID)
	}
	return userID, companyID, true
}

func (s *svcImpl) validateScopeOwnership(ctx context.Context, userID int64, scopeType string, scopeID int64) error {
	switch scopeType {
	case "global":
		return nil
	case "intel":
		if scopeID <= 0 {
			return fmt.Errorf("公告 ID 无效")
		}
		var count int64
		if err := s.repo.DB().WithContext(ctx).
			Model(&model.TenderIntelNotice{}).
			Where("id = ?", scopeID).
			Count(&count).Error; err != nil || count == 0 {
			return fmt.Errorf("招标公告不存在")
		}
		return nil
	case "analysis":
		if scopeID <= 0 {
			return fmt.Errorf("解析项目 ID 无效")
		}
		var count int64
		if err := s.repo.DB().WithContext(ctx).
			Model(&model.BidAnalysisV3Project{}).
			Where("id = ? AND user_id = ?", scopeID, userID).
			Count(&count).Error; err != nil || count == 0 {
			return fmt.Errorf("招标解析项目不存在或无访问权限")
		}
		return nil
	default:
		return fmt.Errorf("不支持的会话作用域")
	}
}

func (s *svcImpl) resolveUserLLMConfig(ctx context.Context, userID int64) (agentclient.LLMConfig, error) {
	llmCtx := repollm.WithUserID(ctx, userID)
	cfg := repollm.ResolveConfig(llmCtx, llmFeatureBidAsk)
	if cfg == nil || strings.TrimSpace(cfg.APIKey) == "" || strings.TrimSpace(cfg.BaseURL) == "" {
		return agentclient.LLMConfig{}, fmt.Errorf("请先在“模型配置”中配置“评标 / 问标”模型或全局默认模型")
	}
	maxOut := cfg.DefaultMaxTokens
	if maxOut <= 0 {
		maxOut = 8192
	}
	ctxWin := cfg.ContextWindowTokens
	if ctxWin <= 0 {
		ctxWin = 32768
	}
	return agentclient.LLMConfig{
		BaseURL:             cfg.BaseURL,
		APIKey:              cfg.APIKey,
		Model:               cfg.Model,
		EndpointPath:        cfg.EndpointPath,
		ContextWindowTokens: ctxWin,
		MaxOutputTokens:     maxOut,
		Temperature:         0.2,
	}, nil
}

func (s *svcImpl) resolveOptionalEmbeddingConfig(ctx context.Context) *agentclient.EmbeddingConfig {
	resolved, _, err := s.sysllm.ResolveEmbedding(ctx)
	if err != nil || resolved == nil || strings.TrimSpace(resolved.APIKey) == "" {
		return nil
	}
	return &agentclient.EmbeddingConfig{
		BaseURL:      resolved.BaseURL,
		APIKey:       resolved.APIKey,
		Model:        resolved.Model,
		EndpointPath: resolved.EndpointPath,
		Dimensions:   resolved.Dimensions,
	}
}

func prepareSSE(c *gin.Context) http.Flusher {
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	flusher, _ := c.Writer.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	return flusher
}

func writeSSE(c *gin.Context, flusher http.Flusher, event string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	writeRawSSE(c, flusher, event, raw)
}

func writeRawSSE(c *gin.Context, flusher http.Flusher, event string, raw json.RawMessage) {
	if event == "" {
		event = "message"
	}
	_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, string(raw))
	if flusher != nil {
		flusher.Flush()
	}
}

func newSessionID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("ask_%d", time.Now().UnixNano())
	}
	return "ask_" + hex.EncodeToString(b[:])
}

func deriveSessionTitle(msg string) string {
	clean := strings.TrimSpace(strings.ReplaceAll(msg, "\n", " "))
	runes := []rune(clean)
	if len(runes) <= 36 {
		return clean
	}
	return string(runes[:36]) + "…"
}
