package material

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/entity"
)

var assetTypeLabels = map[string]string{
	"qualification": "企业资质",
	"performance":   "企业业绩",
	"personnel":     "核心人员",
	"product":       "产品与知产",
	"template":      "标书模板",
}

func AssetTypeLabel(t string) string {
	if label, ok := assetTypeLabels[strings.TrimSpace(t)]; ok {
		return label
	}
	return t
}

func IsValidAssetType(t string) bool {
	_, ok := assetTypeLabels[strings.TrimSpace(t)]
	return ok
}

func computeValidityStatus(validTo *time.Time, now time.Time) string {
	if validTo == nil || validTo.IsZero() {
		return ""
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	vt := time.Date(validTo.Year(), validTo.Month(), validTo.Day(), 0, 0, 0, 0, time.Local)
	if vt.Before(today) {
		return "expired"
	}
	if !vt.After(today.AddDate(0, 0, 30)) {
		return "expiring_soon"
	}
	return "valid"
}

func formatDatePtr(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

func ParseTagsJSON(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var out []string
	if json.Unmarshal([]byte(raw), &out) == nil && len(out) > 0 {
		return out
	}
	return nil
}

func ParseAttrsJSON(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var out map[string]any
	if json.Unmarshal([]byte(raw), &out) == nil && len(out) > 0 {
		return out
	}
	return nil
}

func (s *svcImpl) CreateAsset(ctx context.Context, asset *model.MaterialAsset) error {
	return s.db.WithContext(ctx).Create(asset).Error
}

func (s *svcImpl) GetAssetForUser(ctx context.Context, userID, id int64) (*model.MaterialAsset, error) {
	if userID <= 0 || id <= 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var row model.MaterialAsset
	if err := s.db.WithContext(ctx).
		Where("id = ? AND user_id = ? AND status = 1", id, userID).
		First(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *svcImpl) UpdateAssetForUser(ctx context.Context, userID, id int64, fields map[string]interface{}) error {
	if userID <= 0 || id <= 0 {
		return gorm.ErrRecordNotFound
	}
	res := s.db.WithContext(ctx).
		Model(&model.MaterialAsset{}).
		Where("id = ? AND user_id = ? AND status = 1", id, userID).
		Updates(fields)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (s *svcImpl) UpdateAssetSystemFields(ctx context.Context, id int64, fields map[string]interface{}) error {
	if id <= 0 || len(fields) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).
		Model(&model.MaterialAsset{}).
		Where("id = ?", id).
		Updates(fields).Error
}

func (s *svcImpl) MarkAssetsIndexSynced(ctx context.Context, userID int64, ids []int64) error {
	if userID <= 0 || len(ids) == 0 {
		return nil
	}
	now := time.Now()
	return s.db.WithContext(ctx).
		Model(&model.MaterialAsset{}).
		Where("user_id = ? AND id IN ?", userID, ids).
		Updates(map[string]interface{}{
			"index_status": "synced",
			"indexed_at":   now,
			"last_error":   "",
		}).Error
}

func (s *svcImpl) ListAssets(ctx context.Context, param ListParam) ([]*entity.MaterialListItem, int64, error) {
	if param.AuthUserID <= 0 {
		return []*entity.MaterialListItem{}, 0, nil
	}
	if param.PageNum <= 0 {
		param.PageNum = 1
	}
	if param.PageSize <= 0 {
		param.PageSize = 10
	}

	now := time.Now()
	todayStr := now.Format("2006-01-02")
	soonStr := now.AddDate(0, 0, 30).Format("2006-01-02")

	base := s.db.WithContext(ctx).
		Model(&model.MaterialAsset{}).
		Where("user_id = ? AND status = 1", param.AuthUserID)

	if t := strings.TrimSpace(param.Type); t != "" {
		base = base.Where("asset_type = ?", t)
	}
	if st := strings.TrimSpace(param.SubType); st != "" {
		base = base.Where("sub_type = ?", st)
	}
	if kw := strings.TrimSpace(param.Keyword); kw != "" {
		like := "%" + kw + "%"
		base = base.Where("(name LIKE ? OR description LIKE ? OR sub_type LIKE ? OR tags_json LIKE ? OR attrs_json LIKE ?)",
			like, like, like, like, like)
	}
	switch strings.TrimSpace(param.ValidStatus) {
	case "expired":
		base = base.Where("valid_to IS NOT NULL AND valid_to < ?", todayStr)
	case "expiring_soon":
		base = base.Where("valid_to IS NOT NULL AND valid_to >= ? AND valid_to <= ?", todayStr, soonStr)
	case "valid":
		base = base.Where("valid_to IS NOT NULL AND valid_to > ?", soonStr)
	}

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []*entity.MaterialListItem{}, 0, nil
	}

	var assets []*model.MaterialAsset
	offset := (param.PageNum - 1) * param.PageSize
	if err := base.Order("id DESC").Offset(offset).Limit(param.PageSize).Find(&assets).Error; err != nil {
		return nil, 0, err
	}

	// 批量查询附件数（文档 + 直接上传图片），零 N+1
	ids := make([]int64, 0, len(assets))
	userIDSet := make(map[int64]struct{})
	companyIDSet := make(map[int32]struct{})
	for _, a := range assets {
		ids = append(ids, a.ID)
		if a.UserID > 0 {
			userIDSet[a.UserID] = struct{}{}
		}
		if a.CompanyID > 0 {
			companyIDSet[a.CompanyID] = struct{}{}
		}
	}

	fileCounts := make(map[int64]int64, len(ids))
	var fRows []struct {
		MaterialID int64
		Cnt        int64
	}
	_ = s.db.WithContext(ctx).Table("material_file_info").
		Select("material_id, COUNT(*) AS cnt").
		Where("material_id IN ?", ids).
		Group("material_id").Scan(&fRows).Error
	for _, r := range fRows {
		fileCounts[r.MaterialID] += r.Cnt
	}
	var imgRows []struct {
		MaterialID int64
		Cnt        int64
	}
	_ = s.db.WithContext(ctx).Table("material_image_info").
		Select("material_id, COUNT(*) AS cnt").
		Where("material_id IN ? AND material_file_id = 0", ids).
		Group("material_id").Scan(&imgRows).Error
	for _, r := range imgRows {
		fileCounts[r.MaterialID] += r.Cnt
	}

	userNames := make(map[int64]string)
	if len(userIDSet) > 0 {
		uids := make([]int64, 0, len(userIDSet))
		for uid := range userIDSet {
			uids = append(uids, uid)
		}
		var uRows []struct {
			UserID int64
			Name   string
		}
		_ = s.db.WithContext(ctx).Table("user").
			Select("user_id, CASE WHEN nickname <> '' THEN nickname ELSE username END AS name").
			Where("user_id IN ?", uids).Scan(&uRows).Error
		for _, r := range uRows {
			userNames[r.UserID] = r.Name
		}
	}

	companyNames := make(map[int32]string)
	if len(companyIDSet) > 0 {
		cids := make([]int32, 0, len(companyIDSet))
		for cid := range companyIDSet {
			cids = append(cids, cid)
		}
		var cRows []struct {
			ID   int32
			Name string
		}
		_ = s.db.WithContext(ctx).Table("company").
			Select("id, name").Where("id IN ?", cids).Scan(&cRows).Error
		for _, r := range cRows {
			companyNames[r.ID] = r.Name
		}
	}

	out := make([]*entity.MaterialListItem, 0, len(assets))
	for _, a := range assets {
		out = append(out, &entity.MaterialListItem{
			ID:             a.ID,
			Name:           a.Name,
			Type:           a.AssetType,
			TypeName:       AssetTypeLabel(a.AssetType),
			SubType:        a.SubType,
			Description:    a.Description,
			Tags:           ParseTagsJSON(a.TagsJSON),
			Attrs:          ParseAttrsJSON(a.AttrsJSON),
			ValidFrom:      formatDatePtr(a.ValidFrom),
			ValidTo:        formatDatePtr(a.ValidTo),
			ValidityStatus: computeValidityStatus(a.ValidTo, now),
			ContractAmount: a.ContractAmount,
			ProjectDate:    formatDatePtr(a.ProjectDate),
			OcrStatus:      a.OcrStatus,
			IndexStatus:    a.IndexStatus,
			LastError:      a.LastError,
			FileCount:      fileCounts[a.ID],
			CompanyID:      a.CompanyID,
			CompanyName:    companyNames[a.CompanyID],
			UserID:         a.UserID,
			UserName:       userNames[a.UserID],
			CreatedTime:    a.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	return out, total, nil
}

func (s *svcImpl) GetAssetStatsForUser(ctx context.Context, userID int64) (*entity.MaterialAssetStatsResp, error) {
	resp := &entity.MaterialAssetStatsResp{
		ByType: map[string]int64{
			"qualification": 0,
			"performance":   0,
			"personnel":     0,
			"product":       0,
			"template":      0,
		},
	}
	if userID <= 0 {
		return resp, nil
	}
	var assets []*model.MaterialAsset
	if err := s.db.WithContext(ctx).
		Select("asset_type, valid_to, index_status").
		Where("user_id = ? AND status = 1", userID).
		Find(&assets).Error; err != nil {
		return nil, err
	}
	now := time.Now()
	for _, a := range assets {
		resp.Total++
		resp.ByType[a.AssetType]++
		switch computeValidityStatus(a.ValidTo, now) {
		case "expired":
			resp.Expired++
		case "expiring_soon":
			resp.ExpiringSoon++
		}
		if a.IndexStatus == "synced" {
			resp.IndexedCount++
		} else {
			resp.PendingIndexCount++
		}
	}
	return resp, nil
}

func (s *svcImpl) deleteAssetGraphTx(ctx context.Context, userID, id int64) (*DeleteMaterialResult, error) {
	if userID <= 0 || id <= 0 {
		return nil, gorm.ErrRecordNotFound
	}
	result := &DeleteMaterialResult{}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var asset model.MaterialAsset
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND user_id = ? AND status = 1", id, userID).
			First(&asset).Error; err != nil {
			return err
		}
		var files []*model.MaterialFileInfo
		if err := tx.Where("material_id = ?", id).Find(&files).Error; err != nil {
			return fmt.Errorf("查询素材文件: %w", err)
		}
		var images []*model.MaterialImageInfo
		if err := tx.Where("material_id = ?", id).Find(&images).Error; err != nil {
			return fmt.Errorf("查询素材图片: %w", err)
		}
		keys := map[string]struct{}{}
		for _, f := range files {
			if k := strings.TrimSpace(f.ObjectKey); k != "" {
				keys[k] = struct{}{}
			}
		}
		for _, img := range images {
			if k := strings.TrimSpace(img.ObjectKey); k != "" {
				keys[k] = struct{}{}
			}
			if k := strings.TrimSpace(img.OriginObjectKey); k != "" {
				keys[k] = struct{}{}
			}
		}
		for k := range keys {
			result.ObjectKeys = append(result.ObjectKeys, k)
		}
		if err := tx.Where("material_id = ?", id).Delete(&model.MaterialOcrResult{}).Error; err != nil {
			return fmt.Errorf("删除素材OCR: %w", err)
		}
		if err := tx.Where("material_id = ?", id).Delete(&model.MaterialImageInfo{}).Error; err != nil {
			return fmt.Errorf("删除素材图片: %w", err)
		}
		if err := tx.Where("material_id = ?", id).Delete(&model.MaterialFileInfo{}).Error; err != nil {
			return fmt.Errorf("删除素材文件: %w", err)
		}
		if err := tx.Delete(&asset).Error; err != nil {
			return fmt.Errorf("删除素材主记录: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(result.ObjectKeys)
	return result, nil
}
