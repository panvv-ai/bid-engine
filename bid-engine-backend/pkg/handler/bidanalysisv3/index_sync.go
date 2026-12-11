package bidanalysisv3

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/entity"
	"bid-engine/pkg/repo/agentclient"
	askrepo "bid-engine/pkg/repo/bidask"
	"bid-engine/pkg/repo/sysllm"
)

const (
	tenderIndexBatchSize = 80
	tenderIndexTimeout   = 90 * time.Second
	riskBlockIDBase      = int64(1_000_000_000_000)
)

// syncTenderBlocksAsync 在解析阶段完成后异步幂等推送 idx_tender_blocks，绝不阻塞主解析流水线。
func (s *Service) syncTenderBlocksAsync(projectID, runID int64, stage string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), tenderIndexTimeout)
		defer cancel()
		replace := stage == "document_parsing"
		includeClausesAndRisks := stage == "content_consolidating"
		if _, err := s.SyncProjectTenderBlocks(ctx, projectID, runID, replace, includeClausesAndRisks); err != nil {
			s.logger.Warnw("异步同步招标块向量索引失败", "project_id", projectID, "run_id", runID, "stage", stage, "err", err)
		}
	}()
}

// deleteTenderBlocksBestEffort 删除项目或重跑时带重试清理 idx_tender_blocks。
func (s *Service) deleteTenderBlocksBestEffort(ctx context.Context, companyID, userID, projectID int64) {
	if projectID <= 0 {
		return
	}
	cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if err := agentclient.RetryBestEffort(cleanCtx, 3, 300*time.Millisecond, func(callCtx context.Context) error {
		return agentclient.GetInstance().DeleteTenderBlocks(callCtx, companyID, userID, projectID, "")
	}); err != nil {
		s.logger.Warnw("清理招标块向量索引失败（已重试）", "project_id", projectID, "err", err)
	}
}

// CleanupDeletedProjectAsync 统一异步清理已删除 V3 解析项目的外部派生资源：
// 1. MinIO 原件/规范化 PDF 等资产（通过 deletion_job）
// 2. agent-postgres idx_tender_blocks 向量索引（带重试）
// 3. 关联评标/问标会话的 LangGraph Checkpointer 状态（带重试）
func (s *Service) CleanupDeletedProjectAsync(
	companyID, userID, projectID, jobID int64,
	askSessions []agentclient.AskSessionRef,
) {
	go func() {
		bg := context.Background()
		if jobID > 0 {
			if err := s.processDeletionJob(bg, jobID, projectID); err != nil {
				s.logger.Warnw("V3项目后台对象清理未完成", "project_id", projectID, "job_id", jobID, "err", err)
			}
		}
		s.deleteTenderBlocksBestEffort(bg, companyID, userID, projectID)
		if len(askSessions) > 0 {
			if err := askrepo.PurgeCheckpointsBestEffort(bg, companyID, userID, askSessions); err != nil {
				s.logger.Warnw("清理V3项目关联问标会话Checkpointer失败（已重试）",
					"project_id", projectID, "sessions", len(askSessions), "err", err)
			}
		}
	}()
}

// EnsureTenderBlocksIndexed 供问标模块调用：若存量项目尚未同步索引，则按需构建一次。
func (s *Service) EnsureTenderBlocksIndexed(ctx context.Context, projectID, userID int64) error {
	p, err := s.repo.Project(ctx, projectID, userID)
	if err != nil {
		return err
	}
	if p.CurrentRunID <= 0 {
		return nil
	}
	status, err := agentclient.GetInstance().GetTenderBlocksStatus(ctx, int64(p.UserCompanyID), p.UserID, p.ID)
	if err == nil && status != nil && status.Indexed && status.RunID == p.CurrentRunID {
		return nil
	}
	_, err = s.SyncProjectTenderBlocks(ctx, p.ID, p.CurrentRunID, true, true)
	return err
}

// SyncTenderBlocksIndex 对外手动重建/同步招标块索引接口（POST /zb/v3/projects/:id/sync-index）。
func (s *Service) SyncTenderBlocksIndex(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	uid := entity.GetUserIDFromCtx(c)
	p, err := s.repo.Project(c, id, uid)
	if err != nil {
		c.JSON(404, gin.H{"code": 404, "msg": "项目不存在"})
		return
	}
	if p.CurrentRunID <= 0 {
		c.JSON(400, gin.H{"code": 400, "msg": "项目尚无已完成的解析结果"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), tenderIndexTimeout)
	defer cancel()
	res, err := s.SyncProjectTenderBlocks(ctx, p.ID, p.CurrentRunID, true, true)
	if err != nil {
		s.logger.Warnw("手动重建招标块索引失败", "project_id", p.ID, "err", err)
		c.JSON(500, gin.H{"code": 500, "msg": "同步招标索引失败：" + err.Error()})
		return
	}
	c.JSON(200, gin.H{"code": 200, "data": res, "msg": "招标书检索索引已同步"})
}

// SyncProjectTenderBlocks 汇总指定 run 的正文块、章节映射、条款与风险并分批推送至 bid-agent idx_tender_blocks。
func (s *Service) SyncProjectTenderBlocks(
	ctx context.Context,
	projectID, runID int64,
	replaceProject bool,
	includeClausesAndRisks bool,
) (*agentclient.TenderBlocksUpsertResult, error) {
	p, err := s.repo.Project(ctx, projectID, 0)
	if err != nil {
		return nil, err
	}
	if runID <= 0 {
		runID = p.CurrentRunID
	}
	if runID <= 0 {
		return &agentclient.TenderBlocksUpsertResult{}, nil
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

	// 1. 章节映射：block_id -> chapter_title，chapter_id -> chapter_title
	chapterTitleByID := make(map[int64]string)
	var chapters []*model.BidAnalysisV3Chapter
	_ = s.repo.DB().WithContext(ctx).Where("run_id=?", runID).Order("sort_order,id").Find(&chapters).Error
	for _, ch := range chapters {
		chapterTitleByID[ch.ID] = strings.TrimSpace(ch.ChapterTitle)
	}
	chapterTitleByBlockID := make(map[int64]string)
	var chapterBlocks []*model.BidAnalysisV3ChapterBlock
	_ = s.repo.DB().WithContext(ctx).Where("run_id=?", runID).Find(&chapterBlocks).Error
	for _, cb := range chapterBlocks {
		if title := chapterTitleByID[cb.ChapterID]; title != "" {
			chapterTitleByBlockID[cb.BlockID] = title
		}
	}

	items := make([]agentclient.TenderBlockIndexItem, 0, 256)

	// 2. 文档正文块（block_id > 0）
	var docBlocks []*model.BidAnalysisV3DocumentBlock
	if err := s.repo.DB().WithContext(ctx).
		Where("project_id=? AND run_id=?", projectID, runID).
		Order("page_no,sort_order,id").
		Find(&docBlocks).Error; err != nil {
		return nil, err
	}
	for _, b := range docBlocks {
		txt := strings.TrimSpace(b.Text)
		if txt == "" {
			txt = strings.TrimSpace(b.OriginalText)
		}
		if txt == "" {
			continue
		}
		items = append(items, agentclient.TenderBlockIndexItem{
			BlockID:      b.ID,
			RunID:        runID,
			ChapterTitle: chapterTitleByBlockID[b.ID],
			PageNo:       b.PageNo,
			BlockType:    "text",
			Importance:   "",
			Content:      txt,
		})
	}

	// 3. 整合后的条款与风险（block_id < 0，避免与 document_block.id 冲突）
	if includeClausesAndRisks {
		var clauses []*model.BidAnalysisV3Clause
		_ = s.repo.DB().WithContext(ctx).
			Where("project_id=? AND run_id=?", projectID, runID).
			Order("sort_order,id").
			Find(&clauses).Error

		clausePageMap := make(map[int64]int32)
		var clauseEvidences []*model.BidAnalysisV3ClauseEvidence
		_ = s.repo.DB().WithContext(ctx).
			Where("run_id=?", runID).
			Order("clause_id,sort_order,id").
			Find(&clauseEvidences).Error
		for _, ev := range clauseEvidences {
			if _, exists := clausePageMap[ev.ClauseID]; !exists && ev.PageNo > 0 {
				clausePageMap[ev.ClauseID] = ev.PageNo
			}
		}

		for _, cl := range clauses {
			body := strings.TrimSpace(cl.Title)
			if content := strings.TrimSpace(cl.Content); content != "" {
				body = fmt.Sprintf("%s\n%s", body, content)
			}
			if interp := strings.TrimSpace(cl.AiInterpretation); interp != "" {
				body = fmt.Sprintf("%s\n解读：%s", body, interp)
			}
			if strings.TrimSpace(body) == "" {
				continue
			}
			items = append(items, agentclient.TenderBlockIndexItem{
				BlockID:      -cl.ID,
				RunID:        runID,
				ChapterTitle: chapterTitleByID[cl.ChapterID],
				PageNo:       clausePageMap[cl.ID],
				BlockType:    "clause",
				Importance:   strings.TrimSpace(cl.Importance),
				Content:      body,
			})
		}

		var summary model.BidAnalysisV3Summary
		if err := s.repo.DB().WithContext(ctx).Where("run_id=?", runID).First(&summary).Error; err == nil && strings.TrimSpace(summary.SummaryJSON) != "" {
			var parsed struct {
				Risks []any `json:"risks"`
			}
			if json.Unmarshal([]byte(summary.SummaryJSON), &parsed) == nil {
				for idx, rawRisk := range parsed.Risks {
					var riskText string
					switch v := rawRisk.(type) {
					case string:
						riskText = strings.TrimSpace(v)
					case map[string]any:
						if t, ok := v["text"].(string); ok {
							riskText = strings.TrimSpace(t)
						}
						// 整编后的条目带标题、影响与建议，一并入索引便于问标检索。
						parts := []string{}
						for _, key := range []string{"title", "impact", "action", "clarify_question"} {
							if extra, ok := v[key].(string); ok && strings.TrimSpace(extra) != "" {
								parts = append(parts, strings.TrimSpace(extra))
							}
						}
						if len(parts) > 0 && riskText != "" {
							riskText = parts[0] + "\n" + riskText
							if len(parts) > 1 {
								riskText += "\n" + strings.Join(parts[1:], "\n")
							}
						}
					}
					if riskText == "" {
						continue
					}
					items = append(items, agentclient.TenderBlockIndexItem{
						BlockID:      -(riskBlockIDBase + int64(idx+1)),
						RunID:        runID,
						ChapterTitle: "核心风险提示",
						PageNo:       0,
						BlockType:    "risk",
						Importance:   "high",
						Content:      riskText,
					})
				}
			}
		}
	}

	client := agentclient.GetInstance()
	total := &agentclient.TenderBlocksUpsertResult{}
	if len(items) == 0 {
		if replaceProject {
			_ = client.DeleteTenderBlocks(ctx, int64(p.UserCompanyID), p.UserID, projectID, "")
		}
		return total, nil
	}

	for start := 0; start < len(items); start += tenderIndexBatchSize {
		end := start + tenderIndexBatchSize
		if end > len(items) {
			end = len(items)
		}
		batchReplace := replaceProject && start == 0
		res, err := client.UpsertTenderBlocks(
			ctx,
			int64(p.UserCompanyID),
			p.UserID,
			projectID,
			runID,
			embCfg,
			items[start:end],
			batchReplace,
		)
		if err != nil {
			return total, err
		}
		total.Upserted += res.Upserted
		total.Embedded += res.Embedded
		if res.EmbeddingDim > 0 {
			total.EmbeddingDim = res.EmbeddingDim
		}
	}
	return total, nil
}
