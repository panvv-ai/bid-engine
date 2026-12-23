package bidgen

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/entity"
	"bid-engine/pkg/repo/agentclient"
	"bid-engine/pkg/repo/docling"
	"bid-engine/pkg/service/biddoc"
)

// tryRunTemplateOutlineGraph 优先调用 bid-agent TemplateOutlineGraph 提炼模板大纲与富规格
// （章节角色、原样表单骨架、写作要点与 4 类素材预检），正文保持仅标题骨架避免旧项目内容串台。
func (s *svcImpl) tryRunTemplateOutlineGraph(
	ctx context.Context,
	proj *model.BidGenProject,
	parseResult *docling.ParseResult,
	rawHeadings []templateHeading,
) (bool, error) {
	if s.agent == nil || proj == nil {
		return false, nil
	}
	llmCfg, _, embCfg, err := s.resolveBidGenAgentConfigs(ctx, proj.UserID)
	if err != nil {
		s.logger.Warnw("模板解析跳过 LangGraph 升级引擎（模型未配置），回退本地提取", "project_id", proj.ID, "err", err)
		return false, nil
	}

	headingsIn := make([]agentclient.TemplateHeadingInput, 0, len(rawHeadings))
	for _, h := range rawHeadings {
		headingsIn = append(headingsIn, agentclient.TemplateHeadingInput{
			Title: h.Title,
			Level: h.Level,
			Label: h.Label,
		})
	}
	excerpt := strings.TrimSpace(parseResult.Markdown)
	if excerpt == "" {
		excerpt = strings.TrimSpace(parseResult.Text)
	}
	if len([]rune(excerpt)) > 22000 {
		excerpt = string([]rune(excerpt)[:22000])
	}

	resp, err := s.agent.ParseTemplateOutline(ctx, int64(proj.UserCompanyID), proj.UserID, agentclient.TemplateOutlineParseRequest{
		ProjectID:        proj.ID,
		ProjectName:      proj.Name,
		TemplateFileName: proj.SourceFileName,
		Headings:         headingsIn,
		DocExcerpt:       excerpt,
		LLMConfig:        llmCfg,
		EmbeddingConfig:  embCfg,
	})
	if err != nil || resp == nil || len(resp.Nodes) == 0 {
		s.logger.Warnw("TemplateOutlineGraph 调用失败或结果为空，回退本地大纲提取", "project_id", proj.ID, "err", err)
		return false, nil
	}

	if _, _, err := s.persistAgentOutlineNodes(ctx, proj.ID, resp.Nodes, "template", true); err != nil {
		return false, err
	}
	s.logger.Infow("TemplateOutlineGraph 模板大纲与规格解析完成",
		"project_id", proj.ID,
		"nodes", len(resp.Nodes),
		"format_templates", resp.Summary.FormatTemplateCount,
		"materials_ready", resp.Summary.MaterialsReady,
		"materials_missing", resp.Summary.MaterialsMissing,
	)
	return true, nil
}

// persistAgentOutlineNodes 原子写入大纲树 + bid_gen_outline_spec 富规格 + 仅标题骨架文档（不引入旧正文）。
func (s *svcImpl) persistAgentOutlineNodes(
	ctx context.Context,
	projectID int64,
	agentNodes []agentclient.OutlineNodeOutput,
	source string,
	markOutlineReview bool,
) ([]entity.BidGenOutlineResp, string, error) {
	if len(agentNodes) == 0 {
		return nil, "", fmt.Errorf("大纲节点不能为空")
	}

	var (
		savedNodes []*model.BidGenOutline
		savedSpecs map[int64]*model.BidGenOutlineSpec
		docJSON    string
	)
	err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("project_id = ?", projectID).Delete(&model.BidGenOutlineSpec{}).Error; err != nil {
			return err
		}
		if err := tx.Where("project_id = ?", projectID).Delete(&model.BidGenOutline{}).Error; err != nil {
			return err
		}

		keyToID := make(map[string]int64, len(agentNodes))
		savedNodes = make([]*model.BidGenOutline, 0, len(agentNodes))
		savedSpecs = make(map[int64]*model.BidGenOutlineSpec, len(agentNodes))

		for idx, an := range agentNodes {
			parentID := int64(0)
			if an.ParentKey != "" {
				parentID = keyToID[an.ParentKey]
			}
			level := an.Level
			if level < 1 {
				level = 1
			}
			if level > 4 {
				level = 4
			}
			matIDsJSON := ""
			if len(an.MaterialIDs) > 0 {
				if b, err := json.Marshal(an.MaterialIDs); err == nil {
					matIDsJSON = string(b)
				}
			}
			sortOrder := an.SortOrder
			if sortOrder <= 0 {
				sortOrder = int32((idx + 1) * 100)
			}
			node := &model.BidGenOutline{
				ProjectID:      projectID,
				ParentID:       parentID,
				Level:          level,
				SortOrder:      sortOrder,
				Title:          strings.TrimSpace(an.Title),
				MaterialIds:    matIDsJSON,
				GenStatus:      OutlineGenPending,
				Source:         source,
				IsRequiredFile: an.IsRequiredFile,
				IsAiSuggested:  an.IsAiSuggested,
			}
			if err := tx.Create(node).Error; err != nil {
				return err
			}
			keyToID[an.NodeKey] = node.ID
			savedNodes = append(savedNodes, node)

			reqMatsJSON := ""
			if len(an.RequiredMaterials) > 0 {
				if b, err := json.Marshal(an.RequiredMaterials); err == nil {
					reqMatsJSON = string(b)
				}
			}
			chapterType := strings.TrimSpace(an.ChapterType)
			if chapterType == "" {
				chapterType = "overview"
			}
			sp := &model.BidGenOutlineSpec{
				OutlineID:             node.ID,
				ProjectID:             projectID,
				ChapterType:           chapterType,
				RequiredMaterialsJSON: reqMatsJSON,
				FormatTemplateText:    an.FormatTemplateText,
				WritingGuidance:       an.WritingGuidance,
				SuggestedWords:        an.SuggestedWords,
			}
			if err := tx.Create(sp).Error; err != nil {
				return err
			}
			savedSpecs[node.ID] = sp
		}

		var err error
		docJSON, err = buildDocFromOutline(savedNodes)
		if err != nil {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "project_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"doc_json", "doc_html"}),
		}).Create(&model.BidGenDocContent{
			ProjectID: projectID,
			DocJSON:   docJSON,
			DocHTML:   "",
		}).Error; err != nil {
			return err
		}

		if markOutlineReview {
			if err := tx.Model(&model.BidGenProject{}).Where("id = ?", projectID).Updates(map[string]interface{}{
				"status":   ProjectStatusOutlineReview,
				"stage":    "",
				"progress": 100,
			}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return buildOutlineRespWithSpecs(savedNodes, savedSpecs), docJSON, nil
}

type outlineAiChatReq struct {
	ProjectID int64  `json:"projectId" binding:"required"`
	Message   string `json:"message" binding:"required"`
}

// OutlineAiChat 空白标书与模板标书 AI 对话式大纲规划（SSE 流式推送 LangGraph 步骤 + Langfuse 追踪 + 落库同步）
// POST /zb/file-gen/outline/ai-chat
func (s *svcImpl) OutlineAiChat(c *gin.Context) {
	var req outlineAiChatReq
	if err := c.ShouldBindJSON(&req); err != nil || req.ProjectID <= 0 || strings.TrimSpace(req.Message) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "请输入项目 ID 与大纲规划指令"})
		return
	}
	userID := entity.GetUserIDFromCtx(c)
	proj, err := s.repo.GetProjectForUser(c, userID, req.ProjectID)
	if err != nil || proj == nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404, "msg": "标书项目不存在"})
		return
	}
	if proj.Status != ProjectStatusOutlineReview {
		c.JSON(http.StatusConflict, gin.H{"code": 409, "msg": "仅在大纲确认阶段支持 AI 对话规划大纲"})
		return
	}
	// 严格遵守产品边界：招标解析来源项目已在蓝图模块具备对话微调，此处仅对空白标书与模板标书开放
	if proj.CreateType != "blank" && proj.CreateType != "template" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "招标解析来源的项目请使用标书蓝图页的 AI 微调功能"})
		return
	}
	if s.agent == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "msg": "AI 编排服务暂不可用"})
		return
	}

	ctx := c.Request.Context()
	llmCfg, _, embCfg, err := s.resolveBidGenAgentConfigs(ctx, userID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "msg": "请先在系统“模型配置”中配置标书生成模型"})
		return
	}

	// 读取当前大纲树与富规格，传入 LangGraph Checkpointer 图谱
	outlineNodes, _ := s.repo.GetOutlineByProjectID(c, proj.ID)
	ordered, _ := biddoc.OrderOutlineTree(outlineNodes)
	specByID := s.loadOutlineSpecMap(ctx, proj.ID)
	curInput := make([]agentclient.CurrentOutlineNodeInput, 0, len(ordered))
	for _, n := range ordered {
		if biddoc.IsDocumentRoot(n) {
			continue
		}
		item := agentclient.CurrentOutlineNodeInput{
			ID:             n.ID,
			ParentID:       n.ParentID,
			Title:          n.Title,
			Level:          n.Level,
			SortOrder:      n.SortOrder,
			IsRequiredFile: n.IsRequiredFile,
			IsAiSuggested:  n.IsAiSuggested,
		}
		if sp := specByID[n.ID]; sp != nil {
			item.ChapterType = sp.ChapterType
			item.WritingGuidance = sp.WritingGuidance
			item.FormatTemplateText = sp.FormatTemplateText
		}
		curInput = append(curInput, item)
	}

	c.Writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)

	writeSSE := func(event string, payload any) {
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, string(b))
		c.Writer.Flush()
	}

	agentReq := agentclient.OutlineChatRequest{
		ProjectID:       proj.ID,
		ProjectName:     proj.Name,
		CreateType:      proj.CreateType,
		UserMessage:     strings.TrimSpace(req.Message),
		CurrentOutline:  curInput,
		LLMConfig:       llmCfg,
		EmbeddingConfig: embCfg,
	}

	err = s.agent.RunOutlineChatStream(ctx, int64(proj.UserCompanyID), userID, agentReq, func(evt agentclient.SSEEvent) error {
		switch evt.Event {
		case "trace":
			var traceObj map[string]any
			if json.Unmarshal(evt.Data, &traceObj) == nil {
				writeSSE("trace", traceObj)
			}
		case "result":
			var res agentclient.OutlineChatResult
			if err := json.Unmarshal(evt.Data, &res); err != nil {
				writeSSE("error", gin.H{"message": "解析 AI 大纲结果失败"})
				return nil
			}
			if len(res.Nodes) == 0 {
				writeSSE("error", gin.H{"message": "AI 未生成有效章节，请补充描述后重试"})
				return nil
			}
			savedOutline, docJSON, err := s.persistAgentOutlineNodes(ctx, proj.ID, res.Nodes, "ai", false)
			if err != nil {
				writeSSE("error", gin.H{"message": "保存大纲失败：" + err.Error()})
				return nil
			}
			writeSSE("result", gin.H{
				"threadId":       res.ThreadID,
				"assistantReply": res.AssistantReply,
				"summary":        res.Summary,
				"traces":         res.Traces,
				"outline":        savedOutline,
				"docJson":        docJSON,
			})
		case "error":
			var errObj map[string]any
			if json.Unmarshal(evt.Data, &errObj) == nil {
				writeSSE("error", errObj)
			} else {
				writeSSE("error", gin.H{"message": "AI 大纲规划失败"})
			}
		}
		return nil
	})
	if err != nil {
		writeSSE("error", gin.H{"message": err.Error()})
	}
}
