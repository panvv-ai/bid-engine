package material

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"bid-engine/pkg/entity"
	"bid-engine/pkg/handler"
	"bid-engine/pkg/repo/agentclient"
	repoMaterial "bid-engine/pkg/repo/material"
	repoSysLLM "bid-engine/pkg/repo/sysllm"
)

var (
	contractAmountNumRe = regexp.MustCompile(`(\d[\d,]*(?:\.\d+)?)`)
	validDateRe         = regexp.MustCompile(`(\d{4})[-/.年](\d{1,2})[-/.月](\d{1,2})`)
)

// SyncMaterialIndexNow 同步将单条素材立即写入 bid-agent 向量索引（用于写标暂停现场补传后立即可检索）。
func (s *svcImpl) SyncMaterialIndexNow(ctx context.Context, companyID int32, userID int64, materialType string, materialID int64) error {
	if userID <= 0 || materialID <= 0 || materialType == "" {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	embCfg, _, err := s.sysllm.ResolveEmbedding(callCtx)
	if err != nil {
		if errors.Is(err, repoSysLLM.ErrNoEmbeddingCandidate) {
			return nil
		}
		return err
	}
	snap, err := s.repo.GetMaterialIndexSnapshot(callCtx, materialType, materialID)
	if err != nil || snap == nil {
		return err
	}
	targetUID := snap.UserID
	if targetUID <= 0 {
		targetUID = userID
	}
	targetCID := snap.CompanyID
	if targetCID <= 0 {
		targetCID = companyID
	}
	item := snapshotToIndexItem(snap)
	if _, err = s.agentClient.UpsertMaterials(callCtx, int64(targetCID), targetUID, toAgentEmbeddingCfg(embCfg), []agentclient.MaterialIndexItem{item}); err != nil {
		_ = s.repo.UpdateAssetSystemFields(callCtx, materialID, map[string]interface{}{"index_status": "failed", "last_error": err.Error()})
		return err
	}
	_ = s.repo.MarkAssetsIndexSynced(callCtx, targetUID, []int64{materialID})
	return nil
}

// SyncUserMaterialsNow 同步将当前用户最新素材库写入 bid-agent 向量索引（用于用户外部上传素材后点击“素材库已更新”重检）。
func (s *svcImpl) SyncUserMaterialsNow(ctx context.Context, companyID int32, userID int64) error {
	if userID <= 0 {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()

	embCfg, _, err := s.sysllm.ResolveEmbedding(callCtx)
	if err != nil {
		if errors.Is(err, repoSysLLM.ErrNoEmbeddingCandidate) {
			return nil
		}
		return err
	}
	snaps, err := s.repo.ListUserMaterialSnapshots(callCtx, userID, "")
	if err != nil {
		return err
	}
	items := make([]agentclient.MaterialIndexItem, 0, len(snaps))
	syncedIDs := make([]int64, 0, len(snaps))
	for _, snap := range snaps {
		items = append(items, snapshotToIndexItem(snap))
		syncedIDs = append(syncedIDs, snap.MaterialID)
	}
	if _, err = s.agentClient.RebuildMaterials(callCtx, int64(companyID), userID, toAgentEmbeddingCfg(embCfg), "", items); err != nil {
		return err
	}
	_ = s.repo.MarkAssetsIndexSynced(callCtx, userID, syncedIDs)
	return nil
}

// syncMaterialIndexAsync 异步将单条素材同步到 bid-agent pgvector 索引（按 user_id 强隔离，兼容个人与企业账号）。
// 失败仅记录告警日志，绝不阻塞 MySQL 主业务写入。
func (s *svcImpl) syncMaterialIndexAsync(companyID int32, userID int64, materialType string, materialID int64) {
	if userID <= 0 || materialID <= 0 || materialType == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()

		embCfg, _, err := s.sysllm.ResolveEmbedding(ctx)
		if err != nil {
			if errors.Is(err, repoSysLLM.ErrNoEmbeddingCandidate) {
				s.logger.Debugw("跳过素材向量同步：尚未配置系统级 Embedding 模型",
					"user_id", userID, "company_id", companyID, "material_type", materialType, "material_id", materialID)
				return
			}
			s.logger.Warnw("素材向量同步：读取 Embedding 配置失败", "err", err)
			return
		}

		snap, err := s.repo.GetMaterialIndexSnapshot(ctx, materialType, materialID)
		if err != nil || snap == nil {
			s.logger.Warnw("素材向量同步：加载素材快照失败",
				"material_type", materialType, "material_id", materialID, "err", err)
			return
		}
		targetUID := snap.UserID
		if targetUID <= 0 {
			targetUID = userID
		}

		item := snapshotToIndexItem(snap)
		if _, err := s.agentClient.UpsertMaterials(ctx, int64(snap.CompanyID), targetUID, toAgentEmbeddingCfg(embCfg), []agentclient.MaterialIndexItem{item}); err != nil {
			s.logger.Warnw("素材向量同步：推送 bid-agent 失败",
				"user_id", targetUID, "company_id", snap.CompanyID, "material_type", materialType, "material_id", materialID, "err", err)
			_ = s.repo.UpdateAssetSystemFields(ctx, materialID, map[string]interface{}{"index_status": "failed", "last_error": err.Error()})
			return
		}
		_ = s.repo.MarkAssetsIndexSynced(ctx, targetUID, []int64{materialID})
	}()
}

// deleteMaterialIndexAsync 异步带重试清理已删除素材的向量索引。
func (s *svcImpl) deleteMaterialIndexAsync(companyID int32, userID int64, materialType string, materialID int64) {
	if userID <= 0 || materialID <= 0 || materialType == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		if err := agentclient.RetryBestEffort(ctx, 3, 300*time.Millisecond, func(callCtx context.Context) error {
			return s.agentClient.DeleteMaterial(callCtx, int64(companyID), userID, materialType, materialID)
		}); err != nil {
			s.logger.Warnw("素材向量删除同步失败（已重试）",
				"user_id", userID, "company_id", companyID, "material_type", materialType, "material_id", materialID, "err", err)
		}
	}()
}

// RebuildMaterialIndex 支持三种粒度的素材向量索引重建：
//   - 指定 material_type + material_ids：仅对指定单条/多条素材执行幂等增量更新（不影响其他素材）
//   - 仅指定 material_type：仅重建该分类（qualification / performance / template）下的素材索引
//   - 两者皆空：全量重建当前用户的全部存量素材索引（换模型兜底）
//
// 路由：POST /material/index/rebuild
func (s *svcImpl) RebuildMaterialIndex(c *gin.Context) {
	u := entity.GetUserFromCtx(c)
	if u == nil || u.UserID <= 0 {
		handler.SendNormalResp(c, entity.ErrCodeNotLogin, "用户未登录", nil)
		return
	}

	var req struct {
		MaterialType string  `json:"material_type"`
		MaterialIDs  []int64 `json:"material_ids"`
	}
	_ = c.ShouldBindJSON(&req)

	mt := strings.TrimSpace(req.MaterialType)
	if mt != "" && !repoMaterial.IsValidAssetType(mt) {
		handler.SendNormalResp(c, entity.ErrCodeParam, "不支持的素材分类 material_type", nil)
		return
	}
	if len(req.MaterialIDs) > 0 && mt == "" {
		handler.SendNormalResp(c, entity.ErrCodeParam, "指定 material_ids 时必须传入 material_type", nil)
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Minute)
	defer cancel()

	embCfg, _, err := s.sysllm.ResolveEmbedding(ctx)
	if err != nil {
		if errors.Is(err, repoSysLLM.ErrNoEmbeddingCandidate) {
			handler.SendNormalResp(c, entity.ErrCodeParam, "尚未配置系统级向量模型（Embedding），请先在系统模型配置中添加", nil)
			return
		}
		handler.SendNormalResp(c, entity.ErrCodeDBRead, "读取向量模型配置失败", nil)
		return
	}

	// 1. 最细粒度：单条/指定多条重建（非模板类先重走 Docling/OCR 持久化到 MySQL，再重新向量化）
	if len(req.MaterialIDs) > 0 {
		if mt != "template" {
			// 先校验素材归属后再逐条重跑 Docling/OCR 并落库 MySQL material_ocr_result
			ownedSnaps, err := s.repo.ListUserMaterialSnapshotsByIDs(ctx, u.UserID, mt, req.MaterialIDs)
			if err != nil {
				s.logger.Warnw("重建素材索引：校验素材归属失败", "user_id", u.UserID, "material_type", mt, "err", err)
				handler.SendNormalResp(c, entity.ErrCodeDBRead, "读取素材失败", nil)
				return
			}
			if len(ownedSnaps) == 0 {
				handler.SendNormalResp(c, entity.ErrCodeNotFound, "未找到指定的素材", nil)
				return
			}
			for _, owned := range ownedSnaps {
				s.runMaterialOcr(c, ctx, u.UserID, owned.MaterialID, mt, true, false)
			}
		}

		snaps, err := s.repo.ListUserMaterialSnapshotsByIDs(ctx, u.UserID, mt, req.MaterialIDs)
		if err != nil {
			s.logger.Warnw("重建素材索引：按 ID 加载素材快照失败", "user_id", u.UserID, "material_type", mt, "err", err)
			handler.SendNormalResp(c, entity.ErrCodeDBRead, "读取素材失败", nil)
			return
		}
		if len(snaps) == 0 {
			handler.SendNormalResp(c, entity.ErrCodeNotFound, "未找到指定的素材", nil)
			return
		}
		items := make([]agentclient.MaterialIndexItem, 0, len(snaps))
		syncedIDs := make([]int64, 0, len(snaps))
		for _, snap := range snaps {
			items = append(items, snapshotToIndexItem(snap))
			syncedIDs = append(syncedIDs, snap.MaterialID)
		}
		res, err := s.agentClient.UpsertMaterials(ctx, int64(u.CompanyID), u.UserID, toAgentEmbeddingCfg(embCfg), items)
		if err != nil {
			s.logger.Warnw("重建素材索引：单条推送 bid-agent 失败", "user_id", u.UserID, "material_type", mt, "err", err)
			handler.SendNormalResp(c, entity.ErrCodeGeneral, "重建素材向量索引失败："+err.Error(), nil)
			return
		}
		_ = s.repo.MarkAssetsIndexSynced(ctx, u.UserID, syncedIDs)
		handler.SendOKResp(c, map[string]any{
			"scope":         "items",
			"material_type": mt,
			"upserted":      res.Upserted,
			"embedding_dim": res.EmbeddingDim,
		})
		return
	}

	// 2. 按分类重建 或 全量重建
	snaps, err := s.repo.ListUserMaterialSnapshots(ctx, u.UserID, mt)
	if err != nil {
		s.logger.Warnw("重建素材索引：读取用户素材快照失败", "user_id", u.UserID, "material_type", mt, "err", err)
		handler.SendNormalResp(c, entity.ErrCodeDBRead, "读取企业素材失败", nil)
		return
	}

	items := make([]agentclient.MaterialIndexItem, 0, len(snaps))
	syncedIDs := make([]int64, 0, len(snaps))
	for _, snap := range snaps {
		items = append(items, snapshotToIndexItem(snap))
		syncedIDs = append(syncedIDs, snap.MaterialID)
	}

	res, err := s.agentClient.RebuildMaterials(ctx, int64(u.CompanyID), u.UserID, toAgentEmbeddingCfg(embCfg), mt, items)
	if err != nil {
		s.logger.Warnw("重建素材索引：调用 bid-agent 失败", "user_id", u.UserID, "material_type", mt, "err", err)
		handler.SendNormalResp(c, entity.ErrCodeGeneral, "重建素材向量索引失败："+err.Error(), nil)
		return
	}
	_ = s.repo.MarkAssetsIndexSynced(ctx, u.UserID, syncedIDs)

	scope := "all"
	if mt != "" {
		scope = "type"
	}
	handler.SendOKResp(c, map[string]any{
		"scope":         scope,
		"material_type": mt,
		"user_id":       u.UserID,
		"company_id":    u.CompanyID,
		"deleted":       res.Deleted,
		"upserted":      res.Upserted,
		"embedding_dim": res.EmbeddingDim,
	})
}

func toAgentEmbeddingCfg(cfg *repoSysLLM.EmbeddingProviderConfig) agentclient.EmbeddingConfig {
	if cfg == nil {
		return agentclient.EmbeddingConfig{}
	}
	return agentclient.EmbeddingConfig{
		BaseURL:      cfg.BaseURL,
		APIKey:       cfg.APIKey,
		Model:        cfg.Model,
		EndpointPath: cfg.EndpointPath,
		Dimensions:   cfg.Dimensions,
	}
}

func snapshotToIndexItem(snap *repoMaterial.MaterialIndexSnapshot) agentclient.MaterialIndexItem {
	var ocrParts []string
	mergedFields := map[string]any{}
	labelSet := map[string]struct{}{}
	labels := make([]string, 0)

	for _, o := range snap.OcrResults {
		if o == nil {
			continue
		}
		if raw := strings.TrimSpace(o.OcrRawText); raw != "" {
			ocrParts = append(ocrParts, raw)
		}
		if sf := strings.TrimSpace(o.StructuredFields); sf != "" {
			var m map[string]any
			if err := json.Unmarshal([]byte(sf), &m); err == nil {
				for k, v := range m {
					if v != nil && strings.TrimSpace(stringifyValue(v)) != "" {
						mergedFields[k] = v
					}
				}
			}
		}
		if o.Labels != "" {
			for _, lb := range strings.Split(o.Labels, ",") {
				lb = strings.TrimSpace(lb)
				if lb == "" {
					continue
				}
				if _, exists := labelSet[lb]; !exists {
					labelSet[lb] = struct{}{}
					labels = append(labels, lb)
				}
			}
		}
	}

	fileNames := make([]string, 0, len(snap.Files))
	for _, f := range snap.Files {
		if f == nil {
			continue
		}
		if fn := strings.TrimSpace(f.Name); fn != "" {
			fileNames = append(fileNames, fn)
		}
	}

	images := make([]agentclient.MaterialImageMeta, 0, len(snap.Images))
	for _, img := range snap.Images {
		if img == nil {
			continue
		}
		images = append(images, agentclient.MaterialImageMeta{
			ImageID:     img.ID,
			Name:        strings.TrimSpace(img.Name),
			Description: strings.TrimSpace(img.Description),
			ObjectKey:   strings.TrimSpace(img.ObjectKey),
		})
	}

	// 先融合 OCR 结构化字段，再用 material_asset 原生确认字段覆盖（确保用户手工修正优先级最高）
	if sub := strings.TrimSpace(snap.SubType); sub != "" {
		mergedFields["sub_type"] = sub
	}
	if snap.ProjectDate != nil && !snap.ProjectDate.IsZero() {
		mergedFields["project_date"] = snap.ProjectDate.Format("2006-01-02")
	}
	for k, v := range repoMaterial.ParseAttrsJSON(snap.AttrsJSON) {
		if v != nil && strings.TrimSpace(stringifyValue(v)) != "" {
			mergedFields[k] = v
		}
	}
	for _, lb := range repoMaterial.ParseTagsJSON(snap.TagsJSON) {
		lb = strings.TrimSpace(lb)
		if lb == "" {
			continue
		}
		if _, exists := labelSet[lb]; !exists {
			labelSet[lb] = struct{}{}
			labels = append(labels, lb)
		}
	}

	var validTo *string
	if snap.ValidTo != nil && !snap.ValidTo.IsZero() {
		f := snap.ValidTo.Format("2006-01-02")
		validTo = &f
	} else {
		validTo = extractNormalizedValidTo(mergedFields)
	}
	var contractAmount *float64
	if snap.ContractAmount != nil && *snap.ContractAmount > 0 {
		v := *snap.ContractAmount
		contractAmount = &v
	} else {
		contractAmount = extractContractAmountYuan(mergedFields)
	}

	return agentclient.MaterialIndexItem{
		MaterialID:     snap.MaterialID,
		MaterialType:   snap.MaterialType,
		Name:           strings.TrimSpace(snap.Name),
		Description:    strings.TrimSpace(snap.Description),
		OcrText:        strings.Join(ocrParts, "\n"),
		StructuredJSON: mergedFields,
		ValidTo:        validTo,
		ContractAmount: contractAmount,
		Labels:         labels,
		FileNames:      fileNames,
		HasImages:      len(images) > 0,
		ImageMeta:      images,
	}
}

func stringifyValue(v any) string {
	switch val := v.(type) {
	case string:
		return val
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(val, 10)
	case int:
		return strconv.Itoa(val)
	default:
		b, _ := json.Marshal(val)
		return string(b)
	}
}

// extractNormalizedValidTo 从结构化字段提取有效截止日期并归一化为 YYYY-MM-DD。
func extractNormalizedValidTo(fields map[string]any) *string {
	if len(fields) == 0 {
		return nil
	}
	raw := strings.TrimSpace(stringifyValue(fields["valid_to"]))
	if raw == "" {
		return nil
	}
	m := validDateRe.FindStringSubmatch(raw)
	if len(m) != 4 {
		return nil
	}
	y, _ := strconv.Atoi(m[1])
	mo, _ := strconv.Atoi(m[2])
	d, _ := strconv.Atoi(m[3])
	if y < 1970 || mo < 1 || mo > 12 || d < 1 || d > 31 {
		return nil
	}
	t := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC)
	if t.Year() != y || int(t.Month()) != mo || t.Day() != d {
		return nil
	}
	formatted := t.Format("2006-01-02")
	return &formatted
}

// extractContractAmountYuan 从结构化字段解析合同金额并统一折算为“元”。
func extractContractAmountYuan(fields map[string]any) *float64 {
	if len(fields) == 0 {
		return nil
	}
	raw := strings.TrimSpace(stringifyValue(fields["contract_amount"]))
	if raw == "" {
		return nil
	}
	m := contractAmountNumRe.FindStringSubmatch(raw)
	if len(m) < 2 {
		return nil
	}
	cleanNum := strings.ReplaceAll(m[1], ",", "")
	val, err := strconv.ParseFloat(cleanNum, 64)
	if err != nil || val <= 0 {
		return nil
	}
	switch {
	case strings.Contains(raw, "亿"):
		val *= 1e8
	case strings.Contains(raw, "万"):
		val *= 1e4
	}
	return &val
}
