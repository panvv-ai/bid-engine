package material

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/db/query"
	"bid-engine/pkg/entity"
)

func (s *svcImpl) ListMaterials(ctx context.Context, param ListParam) ([]*entity.MaterialListItem, int64, error) {
	return s.ListAssets(ctx, param)
}

func (s *svcImpl) DeleteMaterialGraphForUser(ctx context.Context, userID, id int64, materialType string) (*DeleteMaterialResult, error) {
	return s.deleteAssetGraphTx(ctx, userID, id)
}

// MaterialSummary 素材摘要
type MaterialSummary struct {
	ID          int64
	Name        string
	Type        string
	Description string
	UserID      int64
	CompanyID   int32
	CreatedAt   time.Time
}

func (s *svcImpl) LookupMaterialForUser(ctx context.Context, userID, id int64) (*MaterialSummary, error) {
	if ctx == nil || userID <= 0 || id <= 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var a model.MaterialAsset
	if err := s.db.WithContext(ctx).
		Select("id, name, asset_type, description, user_id, company_id, created_at").
		Where("id = ? AND user_id = ? AND status = 1", id, userID).
		First(&a).Error; err != nil {
		return nil, err
	}
	return &MaterialSummary{
		ID: a.ID, Name: a.Name, Type: a.AssetType,
		Description: a.Description, UserID: a.UserID,
		CompanyID: a.CompanyID, CreatedAt: a.CreatedAt,
	}, nil
}

func (s *svcImpl) LookupMaterialsForUser(ctx context.Context, userID int64, ids []int64) ([]*MaterialSummary, error) {
	if ctx == nil || userID <= 0 || len(ids) == 0 {
		return nil, nil
	}
	seen := make(map[int64]bool, len(ids))
	clean := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	if len(clean) == 0 {
		return nil, nil
	}
	var rows []*model.MaterialAsset
	if err := s.db.WithContext(ctx).
		Select("id, name, asset_type, description, user_id, company_id, created_at").
		Where("id IN ? AND user_id = ? AND status = 1", clean, userID).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]*MaterialSummary, 0, len(rows))
	for _, row := range rows {
		result = append(result, &MaterialSummary{
			ID: row.ID, Name: row.Name, Type: row.AssetType,
			Description: row.Description, UserID: row.UserID,
			CompanyID: row.CompanyID, CreatedAt: row.CreatedAt,
		})
	}
	return result, nil
}

func (s *svcImpl) ListCompaniesForUser(ctx context.Context, userID int64) ([]*entity.MaterialCompanyOption, error) {
	if userID <= 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var options []*entity.MaterialCompanyOption
	if err := s.db.WithContext(ctx).Table("material_asset m").
		Select("DISTINCT m.company_id as company_id, c.name").
		Joins("JOIN company c ON m.company_id = c.id").
		Where("m.user_id = ? AND m.status = 1 AND m.company_id > 0", userID).
		Scan(&options).Error; err != nil {
		return nil, err
	}
	return options, nil
}

func (s *svcImpl) ListUsersForUser(ctx context.Context, userID int64) ([]*entity.MaterialUserOption, error) {
	if userID <= 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var option entity.MaterialUserOption
	err := s.db.WithContext(ctx).Table("user").
		Select("user_id, CASE WHEN nickname <> '' THEN nickname ELSE username END as name").
		Where("user_id = ?", userID).Scan(&option).Error
	if err != nil {
		return nil, err
	}
	if option.UserID == 0 {
		return []*entity.MaterialUserOption{}, nil
	}
	return []*entity.MaterialUserOption{&option}, nil
}

func (s *svcImpl) ListMaterialFiles(c *gin.Context, materialID int64) ([]*model.MaterialFileInfo, error) {
	mf := query.Use(s.db).MaterialFileInfo
	return mf.WithContext(c).Where(mf.MaterialID.Eq(materialID)).Order(mf.SortOrder, mf.ID).Find()
}

func (s *svcImpl) GetMaterialFile(c *gin.Context, id int64) (*model.MaterialFileInfo, error) {
	mf := query.Use(s.db).MaterialFileInfo
	return mf.WithContext(c).Where(mf.ID.Eq(id)).First()
}

func (s *svcImpl) GetMaterialFileByObjectKey(c *gin.Context, objectKey string) (*model.MaterialFileInfo, error) {
	mf := query.Use(s.db).MaterialFileInfo
	return mf.WithContext(c).Where(mf.ObjectKey.Eq(objectKey)).First()
}

func (s *svcImpl) CreateMaterialFile(c *gin.Context, f *model.MaterialFileInfo) error {
	mf := query.Use(s.db).MaterialFileInfo
	return mf.WithContext(c).Create(f)
}

func (s *svcImpl) UpdateMaterialFileInfo(c *gin.Context, id int64, fields map[string]interface{}) error {
	if id <= 0 || len(fields) == 0 {
		return fmt.Errorf("invalid params")
	}
	mf := query.Use(s.db).MaterialFileInfo
	_, err := mf.WithContext(c).Where(mf.ID.Eq(id)).Updates(fields)
	return err
}

func (s *svcImpl) UpdateMaterialFileSortOrders(c *gin.Context, materialID int64, ids []int64) error {
	if materialID <= 0 || len(ids) == 0 {
		return fmt.Errorf("invalid params")
	}
	q := query.Use(s.db).MaterialFileInfo
	files, err := q.WithContext(c).Where(q.MaterialID.Eq(materialID), q.ID.In(ids...)).Find()
	if err != nil {
		return err
	}
	if len(files) != len(ids) {
		return fmt.Errorf("存在无效文件")
	}
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f.Name))
		if ext != ".doc" && ext != ".docx" && ext != ".pdf" {
			return fmt.Errorf("仅支持文档文件排序")
		}
	}
	return s.db.WithContext(c).Transaction(func(tx *gorm.DB) error {
		for idx, id := range ids {
			if err := tx.Table("material_file_info").
				Where("material_id = ? AND id = ?", materialID, id).
				Update("sort_order", int32(idx+1)).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *svcImpl) DeleteMaterialFile(c *gin.Context, id int64) error {
	mf := query.Use(s.db).MaterialFileInfo
	_, err := mf.WithContext(c).Where(mf.ID.Eq(id)).Delete(&model.MaterialFileInfo{})
	return err
}

func (s *svcImpl) DeleteMaterialFileGraph(c *gin.Context, id int64) (*model.MaterialFileInfo, []*model.MaterialImageInfo, error) {
	if c == nil || id <= 0 {
		return nil, nil, gorm.ErrRecordNotFound
	}
	var file model.MaterialFileInfo
	var images []*model.MaterialImageInfo
	err := s.db.WithContext(c).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", id).First(&file).Error; err != nil {
			return err
		}
		if err := tx.Where("material_file_id=?", id).Find(&images).Error; err != nil {
			return fmt.Errorf("查询素材文件图片: %w", err)
		}
		if err := tx.Where("material_id=? AND file_id=?", file.MaterialID, id).Delete(&model.MaterialOcrResult{}).Error; err != nil {
			return fmt.Errorf("删除素材文件OCR: %w", err)
		}
		if err := tx.Where("material_file_id=?", id).Delete(&model.MaterialImageInfo{}).Error; err != nil {
			return fmt.Errorf("删除素材文件图片: %w", err)
		}
		if err := tx.Delete(&file).Error; err != nil {
			return fmt.Errorf("删除素材文件: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return &file, images, nil
}

func (s *svcImpl) DeleteMaterialFilesByMaterialID(c *gin.Context, materialID int64) error {
	mf := query.Use(s.db).MaterialFileInfo
	_, err := mf.WithContext(c).Where(mf.MaterialID.Eq(materialID)).Delete(&model.MaterialFileInfo{})
	return err
}

func (s *svcImpl) ListMaterialImages(c *gin.Context, materialID int64) ([]*model.MaterialImageInfo, error) {
	mi := query.Use(s.db).MaterialImageInfo
	return mi.WithContext(c).Where(mi.MaterialID.Eq(materialID)).Order(mi.SortOrder, mi.ID).Find()
}

func (s *svcImpl) ListMaterialImagesByUserID(c *gin.Context, userID int64) ([]*model.MaterialImageInfo, error) {
	mi := query.Use(s.db).MaterialImageInfo
	return mi.WithContext(c).Where(mi.UserID.Eq(userID)).Order(mi.CreatedAt.Desc(), mi.ID.Desc()).Find()
}

func (s *svcImpl) GetMaxMaterialImageSortOrder(c *gin.Context, userID int64, materialID int64) (int32, error) {
	type Row struct {
		MaxSortOrder int32 `json:"max_sort_order"`
	}
	var row Row
	if err := s.db.WithContext(c).
		Table("material_image_info").
		Select("IFNULL(MAX(sort_order), 0) as max_sort_order").
		Where("user_id = ? AND material_id = ?", userID, materialID).
		Scan(&row).Error; err != nil {
		return 0, err
	}
	return row.MaxSortOrder, nil
}

func (s *svcImpl) ListMaterialImagesByFileID(c *gin.Context, materialFileID int64) ([]*model.MaterialImageInfo, error) {
	mi := query.Use(s.db).MaterialImageInfo
	return mi.WithContext(c).Where(mi.MaterialFileID.Eq(materialFileID)).Order(mi.SortOrder, mi.ID).Find()
}

func (s *svcImpl) GetMaterialImage(c *gin.Context, id int64) (*model.MaterialImageInfo, error) {
	if c == nil {
		return nil, fmt.Errorf("context is nil")
	}
	mi := query.Use(s.db).MaterialImageInfo
	return mi.WithContext(c).Where(mi.ID.Eq(id)).First()
}

func (s *svcImpl) GetMaterialImageByObjectKey(c *gin.Context, objectKey string) (*model.MaterialImageInfo, error) {
	if c == nil {
		return nil, fmt.Errorf("context is nil")
	}
	mi := query.Use(s.db).MaterialImageInfo
	return mi.WithContext(c).Where(mi.ObjectKey.Eq(objectKey)).Or(mi.OriginObjectKey.Eq(objectKey)).First()
}

func (s *svcImpl) CreateMaterialImage(c *gin.Context, img *model.MaterialImageInfo) error {
	mi := query.Use(s.db).MaterialImageInfo
	return mi.WithContext(c).Create(img)
}

func (s *svcImpl) UpdateMaterialImageSortOrders(c *gin.Context, materialID int64, imageIDs []int64) error {
	if materialID <= 0 || len(imageIDs) == 0 {
		return fmt.Errorf("invalid params")
	}
	q := query.Use(s.db).MaterialImageInfo
	imgs, err := q.WithContext(c).Where(q.MaterialID.Eq(materialID), q.ID.In(imageIDs...)).Find()
	if err != nil {
		return err
	}
	if len(imgs) != len(imageIDs) {
		return fmt.Errorf("存在无效图片")
	}
	return s.db.WithContext(c).Transaction(func(tx *gorm.DB) error {
		for idx, id := range imageIDs {
			if err := tx.Table("material_image_info").
				Where("material_id = ? AND id = ?", materialID, id).
				Update("sort_order", int32(idx+1)).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *svcImpl) UpdateMaterialImageInfo(c *gin.Context, id int64, fields map[string]interface{}) error {
	if id <= 0 || len(fields) == 0 {
		return fmt.Errorf("invalid params")
	}
	if c == nil {
		return fmt.Errorf("context is nil")
	}
	mi := query.Use(s.db).MaterialImageInfo
	_, err := mi.WithContext(c).Where(mi.ID.Eq(id)).Updates(fields)
	return err
}

func (s *svcImpl) DeleteMaterialImagesByMaterialID(c *gin.Context, materialID int64) error {
	mi := query.Use(s.db).MaterialImageInfo
	_, err := mi.WithContext(c).Where(mi.MaterialID.Eq(materialID)).Delete(&model.MaterialImageInfo{})
	return err
}

func (s *svcImpl) DeleteMaterialImagesByFileID(c *gin.Context, materialFileID int64) error {
	mi := query.Use(s.db).MaterialImageInfo
	_, err := mi.WithContext(c).Where(mi.MaterialFileID.Eq(materialFileID)).Delete(&model.MaterialImageInfo{})
	return err
}

func (s *svcImpl) DeleteMaterialImage(c *gin.Context, id int64) error {
	if c == nil {
		return fmt.Errorf("context is nil")
	}
	return s.db.WithContext(c).Transaction(func(tx *gorm.DB) error {
		var img model.MaterialImageInfo
		if err := tx.Where("id = ?", id).First(&img).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		// 直接上传的图片（MaterialFileID == 0）在 material_ocr_result 中以 file_id = -img.ID 落库，删除时必须一并清理
		if img.MaterialID > 0 && img.MaterialFileID == 0 {
			if err := tx.Where("material_id = ? AND file_id = ?", img.MaterialID, -img.ID).
				Delete(&model.MaterialOcrResult{}).Error; err != nil {
				return fmt.Errorf("删除素材图片OCR: %w", err)
			}
		}
		return tx.Where("id = ?", id).Delete(&model.MaterialImageInfo{}).Error
	})
}

func (s *svcImpl) GetCompanyName(c *gin.Context, companyID int32) (string, error) {
	if companyID <= 0 {
		return "", nil
	}
	var name string
	err := s.db.WithContext(c).Table("company").Select("name").Where("id = ?", companyID).Scan(&name).Error
	if err != nil {
		return "", err
	}
	return name, nil
}

func (s *svcImpl) GetUserName(c *gin.Context, userID int64) (string, error) {
	if userID <= 0 {
		return "", nil
	}
	var result struct {
		Nickname string
		Username string
	}
	err := s.db.WithContext(c).Table("user").Select("nickname, username").Where("user_id = ?", userID).Scan(&result).Error
	if err != nil {
		return "", err
	}
	if result.Nickname != "" {
		return result.Nickname, nil
	}
	return result.Username, nil
}

// ===== MaterialOcrResult CRUD =====

func (s *svcImpl) GetOcrResultByMaterialID(c *gin.Context, materialID int64) ([]*model.MaterialOcrResult, error) {
	m := query.Use(s.db).MaterialOcrResult
	return m.WithContext(c).Where(m.MaterialID.Eq(materialID)).Order(m.ID).Find()
}

func (s *svcImpl) GetOcrResultByID(c *gin.Context, id int64) (*model.MaterialOcrResult, error) {
	m := query.Use(s.db).MaterialOcrResult
	return m.WithContext(c).Where(m.ID.Eq(id)).First()
}

func (s *svcImpl) CreateOcrResult(c *gin.Context, r *model.MaterialOcrResult) error {
	return query.Use(s.db).MaterialOcrResult.WithContext(c).Create(r)
}

func (s *svcImpl) UpdateOcrResult(c *gin.Context, id int64, fields map[string]interface{}) error {
	m := query.Use(s.db).MaterialOcrResult
	_, err := m.WithContext(c).Where(m.ID.Eq(id)).Updates(fields)
	return err
}

func (s *svcImpl) DeleteOcrResultsByMaterialID(c *gin.Context, materialID int64) error {
	m := query.Use(s.db).MaterialOcrResult
	_, err := m.WithContext(c).Where(m.MaterialID.Eq(materialID)).Delete(&model.MaterialOcrResult{})
	return err
}
