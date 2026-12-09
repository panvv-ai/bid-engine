package material

import (
	"context"
	"fmt"
	"strings"

	"bid-engine/pkg/db/model"
)

// MaterialIndexSnapshot 供向量索引同步使用的单条素材完整快照（含 OCR 与图片元数据）。
type MaterialIndexSnapshot struct {
	MaterialID   int64
	MaterialType string // qualification / performance / template
	CompanyID    int32
	UserID       int64
	Name         string
	Description  string
	OcrResults   []*model.MaterialOcrResult
	Files        []*model.MaterialFileInfo
	Images       []*model.MaterialImageInfo
}

// GetMaterialIndexSnapshot 按 (materialType, materialID) 加载单条素材及其 OCR/图片快照（无 Gin 依赖）。
func (s *svcImpl) GetMaterialIndexSnapshot(ctx context.Context, materialType string, materialID int64) (*MaterialIndexSnapshot, error) {
	if materialID <= 0 {
		return nil, fmt.Errorf("invalid materialID")
	}
	var snap MaterialIndexSnapshot
	snap.MaterialID = materialID
	snap.MaterialType = materialType

	switch materialType {
	case "qualification":
		var row model.MaterialQualification
		if err := s.db.WithContext(ctx).First(&row, materialID).Error; err != nil {
			return nil, err
		}
		snap.CompanyID = row.CompanyID
		snap.UserID = row.UserID
		snap.Name = row.Name
		snap.Description = row.Description
	case "performance":
		var row model.MaterialPerformance
		if err := s.db.WithContext(ctx).First(&row, materialID).Error; err != nil {
			return nil, err
		}
		snap.CompanyID = row.CompanyID
		snap.UserID = row.UserID
		snap.Name = row.Name
		snap.Description = row.Description
	case "template":
		var row model.MaterialTemplate
		if err := s.db.WithContext(ctx).First(&row, materialID).Error; err != nil {
			return nil, err
		}
		snap.CompanyID = row.CompanyID
		snap.UserID = row.UserID
		snap.Name = row.Name
		snap.Description = row.Description
	default:
		return nil, fmt.Errorf("unsupported material type: %s", materialType)
	}

	if err := s.db.WithContext(ctx).
		Where("material_id = ? AND status = ?", materialID, "done").
		Order("id ASC").
		Find(&snap.OcrResults).Error; err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).
		Where("material_id = ?", materialID).
		Order("sort_order ASC, id ASC").
		Find(&snap.Files).Error; err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).
		Where("material_id = ?", materialID).
		Order("sort_order ASC, id ASC").
		Find(&snap.Images).Error; err != nil {
		return nil, err
	}
	return &snap, nil
}

// ListUserMaterialSnapshots 批量加载指定用户的全部或指定分类素材快照（无 N+1）。
// materialType 为空时查询全部三类；否则仅查询对应分类表。
func (s *svcImpl) ListUserMaterialSnapshots(ctx context.Context, userID int64, materialType string) ([]*MaterialIndexSnapshot, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("invalid userID")
	}
	mt := strings.TrimSpace(materialType)
	snaps := make([]*MaterialIndexSnapshot, 0)

	if mt == "" || mt == "qualification" {
		var quals []*model.MaterialQualification
		if err := s.db.WithContext(ctx).Where("user_id = ?", userID).Find(&quals).Error; err != nil {
			return nil, err
		}
		for _, q := range quals {
			snaps = append(snaps, &MaterialIndexSnapshot{
				MaterialID: q.ID, MaterialType: "qualification",
				CompanyID: q.CompanyID, UserID: q.UserID,
				Name: q.Name, Description: q.Description,
			})
		}
	}
	if mt == "" || mt == "performance" {
		var perfs []*model.MaterialPerformance
		if err := s.db.WithContext(ctx).Where("user_id = ?", userID).Find(&perfs).Error; err != nil {
			return nil, err
		}
		for _, p := range perfs {
			snaps = append(snaps, &MaterialIndexSnapshot{
				MaterialID: p.ID, MaterialType: "performance",
				CompanyID: p.CompanyID, UserID: p.UserID,
				Name: p.Name, Description: p.Description,
			})
		}
	}
	if mt == "" || mt == "template" {
		var tpls []*model.MaterialTemplate
		if err := s.db.WithContext(ctx).Where("user_id = ?", userID).Find(&tpls).Error; err != nil {
			return nil, err
		}
		for _, t := range tpls {
			snaps = append(snaps, &MaterialIndexSnapshot{
				MaterialID: t.ID, MaterialType: "template",
				CompanyID: t.CompanyID, UserID: t.UserID,
				Name: t.Name, Description: t.Description,
			})
		}
	}

	if err := s.attachSnapshotChildren(ctx, snaps); err != nil {
		return nil, err
	}
	return snaps, nil
}

// ListUserMaterialSnapshotsByIDs 按 (userID, materialType, ids) 批量加载指定素材快照（严格归属校验，无 N+1）。
func (s *svcImpl) ListUserMaterialSnapshotsByIDs(ctx context.Context, userID int64, materialType string, ids []int64) ([]*MaterialIndexSnapshot, error) {
	if userID <= 0 || len(ids) == 0 {
		return []*MaterialIndexSnapshot{}, nil
	}
	snaps := make([]*MaterialIndexSnapshot, 0, len(ids))
	switch strings.TrimSpace(materialType) {
	case "qualification":
		var rows []*model.MaterialQualification
		if err := s.db.WithContext(ctx).Where("user_id = ? AND id IN ?", userID, ids).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			snaps = append(snaps, &MaterialIndexSnapshot{
				MaterialID: r.ID, MaterialType: "qualification",
				CompanyID: r.CompanyID, UserID: r.UserID,
				Name: r.Name, Description: r.Description,
			})
		}
	case "performance":
		var rows []*model.MaterialPerformance
		if err := s.db.WithContext(ctx).Where("user_id = ? AND id IN ?", userID, ids).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			snaps = append(snaps, &MaterialIndexSnapshot{
				MaterialID: r.ID, MaterialType: "performance",
				CompanyID: r.CompanyID, UserID: r.UserID,
				Name: r.Name, Description: r.Description,
			})
		}
	case "template":
		var rows []*model.MaterialTemplate
		if err := s.db.WithContext(ctx).Where("user_id = ? AND id IN ?", userID, ids).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			snaps = append(snaps, &MaterialIndexSnapshot{
				MaterialID: r.ID, MaterialType: "template",
				CompanyID: r.CompanyID, UserID: r.UserID,
				Name: r.Name, Description: r.Description,
			})
		}
	default:
		return nil, fmt.Errorf("unsupported material type: %s", materialType)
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

// DeleteOcrResultsByFileIDs 按 (material_id, file_id IN ...) 精准清理旧 OCR 记录，避免同 ID 不同分类素材误删。
func (s *svcImpl) DeleteOcrResultsByFileIDs(ctx context.Context, materialID int64, fileIDs []int64) error {
	if materialID <= 0 || len(fileIDs) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).
		Where("material_id = ? AND file_id IN ?", materialID, fileIDs).
		Delete(&model.MaterialOcrResult{}).Error
}
