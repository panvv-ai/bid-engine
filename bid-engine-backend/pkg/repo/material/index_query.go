package material

import (
	"context"
	"fmt"
	"strings"
	"time"

	"bid-engine/pkg/db/model"
)

// MaterialIndexSnapshot 供向量索引同步使用的单条资产完整快照（含结构化属性、OCR 与图片元数据）。
type MaterialIndexSnapshot struct {
	MaterialID     int64
	MaterialType   string // qualification / performance / personnel / product / template
	SubType        string
	CompanyID      int32
	UserID         int64
	Name           string
	Description    string
	TagsJSON       string
	AttrsJSON      string
	ValidFrom      *time.Time
	ValidTo        *time.Time
	ContractAmount *float64
	ProjectDate    *time.Time
	OcrResults     []*model.MaterialOcrResult
	Files          []*model.MaterialFileInfo
	Images         []*model.MaterialImageInfo
}

func assetToSnapshot(a *model.MaterialAsset) *MaterialIndexSnapshot {
	return &MaterialIndexSnapshot{
		MaterialID:     a.ID,
		MaterialType:   a.AssetType,
		SubType:        a.SubType,
		CompanyID:      a.CompanyID,
		UserID:         a.UserID,
		Name:           a.Name,
		Description:    a.Description,
		TagsJSON:       a.TagsJSON,
		AttrsJSON:      a.AttrsJSON,
		ValidFrom:      a.ValidFrom,
		ValidTo:        a.ValidTo,
		ContractAmount: a.ContractAmount,
		ProjectDate:    a.ProjectDate,
	}
}

// GetMaterialIndexSnapshot 按 materialID 加载单条资产及其 OCR/图片快照（全局唯一 ID，兼容可选 materialType）。
func (s *svcImpl) GetMaterialIndexSnapshot(ctx context.Context, materialType string, materialID int64) (*MaterialIndexSnapshot, error) {
	if materialID <= 0 {
		return nil, fmt.Errorf("invalid materialID")
	}
	var row model.MaterialAsset
	q := s.db.WithContext(ctx).Where("id = ? AND status = 1", materialID)
	if mt := strings.TrimSpace(materialType); mt != "" {
		q = q.Where("asset_type = ?", mt)
	}
	if err := q.First(&row).Error; err != nil {
		return nil, err
	}
	snap := assetToSnapshot(&row)
	if err := s.attachSnapshotChildren(ctx, []*MaterialIndexSnapshot{snap}); err != nil {
		return nil, err
	}
	return snap, nil
}

// ListUserMaterialSnapshots 批量加载指定用户的全部或指定分类资产快照（单表查询，无 N+1）。
func (s *svcImpl) ListUserMaterialSnapshots(ctx context.Context, userID int64, materialType string) ([]*MaterialIndexSnapshot, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("invalid userID")
	}
	q := s.db.WithContext(ctx).Where("user_id = ? AND status = 1", userID)
	if mt := strings.TrimSpace(materialType); mt != "" {
		q = q.Where("asset_type = ?", mt)
	}
	var rows []*model.MaterialAsset
	if err := q.Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	snaps := make([]*MaterialIndexSnapshot, 0, len(rows))
	for _, r := range rows {
		snaps = append(snaps, assetToSnapshot(r))
	}
	if err := s.attachSnapshotChildren(ctx, snaps); err != nil {
		return nil, err
	}
	return snaps, nil
}

// ListUserMaterialSnapshotsByIDs 按 (userID, materialType, ids) 批量加载指定资产快照（严格归属校验，无 N+1）。
func (s *svcImpl) ListUserMaterialSnapshotsByIDs(ctx context.Context, userID int64, materialType string, ids []int64) ([]*MaterialIndexSnapshot, error) {
	if userID <= 0 || len(ids) == 0 {
		return []*MaterialIndexSnapshot{}, nil
	}
	q := s.db.WithContext(ctx).Where("user_id = ? AND status = 1 AND id IN ?", userID, ids)
	if mt := strings.TrimSpace(materialType); mt != "" {
		q = q.Where("asset_type = ?", mt)
	}
	var rows []*model.MaterialAsset
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	snaps := make([]*MaterialIndexSnapshot, 0, len(rows))
	for _, r := range rows {
		snaps = append(snaps, assetToSnapshot(r))
	}
	if err := s.attachSnapshotChildren(ctx, snaps); err != nil {
		return nil, err
	}
	return snaps, nil
}

func (s *svcImpl) attachSnapshotChildren(ctx context.Context, snaps []*MaterialIndexSnapshot) error {
	if len(snaps) == 0 {
		return nil
	}
	idSet := make(map[int64]struct{}, len(snaps))
	for _, snap := range snaps {
		idSet[snap.MaterialID] = struct{}{}
	}
	ids := make([]int64, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}

	var ocrs []*model.MaterialOcrResult
	if err := s.db.WithContext(ctx).
		Where("material_id IN ? AND status = ?", ids, "done").
		Order("id ASC").
		Find(&ocrs).Error; err != nil {
		return err
	}
	ocrMap := make(map[int64][]*model.MaterialOcrResult, len(ids))
	for _, o := range ocrs {
		ocrMap[o.MaterialID] = append(ocrMap[o.MaterialID], o)
	}

	var files []*model.MaterialFileInfo
	if err := s.db.WithContext(ctx).
		Where("material_id IN ?", ids).
		Order("sort_order ASC, id ASC").
		Find(&files).Error; err != nil {
		return err
	}
	fileMap := make(map[int64][]*model.MaterialFileInfo, len(ids))
	for _, f := range files {
		fileMap[f.MaterialID] = append(fileMap[f.MaterialID], f)
	}

	var imgs []*model.MaterialImageInfo
	if err := s.db.WithContext(ctx).
		Where("material_id IN ?", ids).
		Order("sort_order ASC, id ASC").
		Find(&imgs).Error; err != nil {
		return err
	}
	imgMap := make(map[int64][]*model.MaterialImageInfo, len(ids))
	for _, img := range imgs {
		imgMap[img.MaterialID] = append(imgMap[img.MaterialID], img)
	}

	for _, snap := range snaps {
		snap.OcrResults = ocrMap[snap.MaterialID]
		snap.Files = fileMap[snap.MaterialID]
		snap.Images = imgMap[snap.MaterialID]
	}
	return nil
}

// DeleteOcrResultsByFileIDs 按 (material_id, file_id IN ...) 精准清理旧 OCR 记录。
func (s *svcImpl) DeleteOcrResultsByFileIDs(ctx context.Context, materialID int64, fileIDs []int64) error {
	if materialID <= 0 || len(fileIDs) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).
		Where("material_id = ? AND file_id IN ?", materialID, fileIDs).
		Delete(&model.MaterialOcrResult{}).Error
}
