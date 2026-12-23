package material

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/entity"
	"bid-engine/pkg/handler"
	repoMaterial "bid-engine/pkg/repo/material"
)

// AssetStats 返回当前用户素材库健康度与分类统计
// GET /material/assets/stats
func (s *svcImpl) AssetStats(c *gin.Context) {
	u := entity.GetUserFromCtx(c)
	if u == nil || u.UserID <= 0 {
		handler.SendNormalResp(c, entity.ErrCodeNotLogin, "用户未登录", nil)
		return
	}
	stats, err := s.repo.GetAssetStatsForUser(c.Request.Context(), u.UserID)
	if err != nil {
		handler.SendNormalResp(c, entity.ErrCodeDBRead, "查询统计失败", nil)
		return
	}
	handler.SendOKResp(c, stats)
}

// ListAssets 统一资产列表查询（支持全部分类、子分类、关键字、有效期健康状态筛选）
// GET /material/assets
func (s *svcImpl) ListAssets(c *gin.Context) {
	s.listAssetsByType(c, "")
}

// AddAsset 统一新增资产（支持 multipart 上传附件与结构化业务属性）
// POST /material/assets
func (s *svcImpl) AddAsset(c *gin.Context) {
	assetType := strings.TrimSpace(c.PostForm("asset_type"))
	if assetType == "" {
		assetType = strings.TrimSpace(c.PostForm("type"))
	}
	if !repoMaterial.IsValidAssetType(assetType) {
		handler.SendNormalResp(c, entity.ErrCodeParam, "不支持的资产分类 asset_type", nil)
		return
	}
	s.addAssetByType(c, assetType)
}

// DetailAsset 统一资产详情
// GET /material/assets/:id
func (s *svcImpl) DetailAsset(c *gin.Context) {
	s.detailAssetByType(c, "")
}

// UpdateAsset 统一资产编辑（支持修改名称、描述、子类、标签、结构化属性与有效期/金额）
// PUT /material/assets/:id
func (s *svcImpl) UpdateAsset(c *gin.Context) {
	s.updateAssetByType(c, "")
}

// DeleteAsset 统一资产删除（事务级联清理附件/图片/OCR/OSS/向量索引）
// DELETE /material/assets/:id
func (s *svcImpl) DeleteAsset(c *gin.Context) {
	s.deleteAssetByType(c, "")
}

// ---- 核心人员库（personnel）路由别名 ----
func (s *svcImpl) ListPersonnel(c *gin.Context)   { s.listAssetsByType(c, "personnel") }
func (s *svcImpl) AddPersonnel(c *gin.Context)    { s.addAssetByType(c, "personnel") }
func (s *svcImpl) DetailPersonnel(c *gin.Context) { s.detailAssetByType(c, "personnel") }
func (s *svcImpl) UpdatePersonnel(c *gin.Context) { s.updateAssetByType(c, "personnel") }
func (s *svcImpl) DeletePersonnel(c *gin.Context) { s.deleteAssetByType(c, "personnel") }

// ---- 产品/设备与知识产权库（product）路由别名 ----
func (s *svcImpl) ListProducts(c *gin.Context)   { s.listAssetsByType(c, "product") }
func (s *svcImpl) AddProduct(c *gin.Context)     { s.addAssetByType(c, "product") }
func (s *svcImpl) DetailProduct(c *gin.Context)  { s.detailAssetByType(c, "product") }
func (s *svcImpl) UpdateProduct(c *gin.Context)  { s.updateAssetByType(c, "product") }
func (s *svcImpl) DeleteProduct(c *gin.Context)  { s.deleteAssetByType(c, "product") }

// =========================================================================
// 统一内部实现（所有 5 类资产共用，零重复代码）
// =========================================================================

func (s *svcImpl) listAssetsByType(c *gin.Context, forcedType string) {
	userID := entity.GetUserIDFromCtx(c)
	if userID <= 0 {
		handler.SendNormalResp(c, entity.ErrCodeNotLogin, "用户未登录", nil)
		return
	}
	var req entity.MaterialListReq
	if err := req.Valid(c); err != nil {
		handler.SendNormalResp(c, entity.ErrCodeParam, err.Error(), nil)
		return
	}
	assetType := strings.TrimSpace(forcedType)
	if assetType == "" {
		assetType = req.Type
	}
	list, total, err := s.repo.ListAssets(c.Request.Context(), repoMaterial.ListParam{
		PageNum:     req.PageNum,
		PageSize:    req.PageSize,
		Keyword:     req.Keyword,
		Type:        assetType,
		SubType:     req.SubType,
		ValidStatus: req.ValidStatus,
		AuthUserID:  userID,
	})
	if err != nil {
		handler.SendNormalResp(c, entity.ErrCodeDBRead, "查询失败", nil)
		return
	}
	handler.SendOKResp(c, &entity.MaterialListResp{List: list, Total: total})
}

func (s *svcImpl) addAssetByType(c *gin.Context, assetType string) {
	u := entity.GetUserFromCtx(c)
	if u == nil || u.UserID <= 0 {
		handler.SendNormalResp(c, entity.ErrCodeNotLogin, "用户未登录", nil)
		return
	}
	var req entity.MaterialAddReq
	if err := req.Valid(c); err != nil {
		handler.SendNormalResp(c, entity.ErrCodeParam, err.Error(), nil)
		return
	}
	files, err := getMultipartFiles(c, 5)
	if err != nil {
		handler.SendNormalResp(c, entity.ErrCodeParam, err.Error(), nil)
		return
	}
	// 模板类仍要求上传文件；人员/产品/资质/业绩在有附件时校验格式，也允许人员/产品先建档后补附件
	if assetType == "template" {
		if len(files) == 0 {
			handler.SendNormalResp(c, entity.ErrCodeParam, "请选择模板文档", nil)
			return
		}
		if err := validateMixedFiles(files); err != nil {
			handler.SendNormalResp(c, entity.ErrCodeParam, err.Error(), nil)
			return
		}
	} else if len(files) > 0 {
		if err := validateMixedFiles(files); err != nil {
			handler.SendNormalResp(c, entity.ErrCodeParam, err.Error(), nil)
			return
		}
	} else if assetType == "qualification" || assetType == "performance" {
		handler.SendNormalResp(c, entity.ErrCodeParam, "请上传证明文件或图片", nil)
		return
	}

	ocrStatus := "pending"
	if assetType == "template" || len(files) == 0 {
		ocrStatus = "skipped"
	}

	asset := &model.MaterialAsset{
		UserID:         u.UserID,
		CompanyID:      u.CompanyID,
		AssetType:      assetType,
		SubType:        strings.TrimSpace(req.SubType),
		Name:           req.Name,
		Description:    req.Description,
		TagsJSON:       normalizeTagsInputToJSON(req.Tags),
		AttrsJSON:      normalizeAttrsInputToJSON(req.Attrs),
		ValidFrom:      parseDateOpt(req.ValidFrom),
		ValidTo:        parseDateOpt(req.ValidTo),
		ContractAmount: parseAmountOpt(req.ContractAmount),
		ProjectDate:    parseDateOpt(req.ProjectDate),
		OcrStatus:      ocrStatus,
		IndexStatus:    "pending",
		Status:         1,
	}
	if err := s.repo.CreateAsset(c.Request.Context(), asset); err != nil {
		s.logger.Warnw("创建素材资产失败", "asset_type", assetType, "err", err)
		handler.SendNormalResp(c, entity.ErrCodeDBWrite, "新增失败", nil)
		return
	}
	if len(files) > 0 {
		s.saveUploadedFiles(c, asset.ID, u.UserID, u.CompanyID, files)
		s.triggerPostCreateAsync(c, asset.ID, assetType, req)
	}

	syncNow := strings.EqualFold(strings.TrimSpace(c.PostForm("sync_index")), "true") || strings.TrimSpace(c.PostForm("sync_index")) == "1"
	if syncNow {
		if err := s.SyncMaterialIndexNow(c.Request.Context(), u.CompanyID, u.UserID, assetType, asset.ID); err != nil {
			s.logger.Warnw("资产同步写入向量索引失败，回退异步重试", "id", asset.ID, "asset_type", assetType, "err", err)
			s.syncMaterialIndexAsync(u.CompanyID, u.UserID, assetType, asset.ID)
		}
		imgs, _ := s.repo.ListMaterialImages(c, asset.ID)
		imgList := make([]map[string]interface{}, 0, len(imgs))
		for _, im := range imgs {
			imgList = append(imgList, map[string]interface{}{
				"id": im.ID, "name": im.Name, "object_key": im.ObjectKey,
			})
		}
		handler.SendOKResp(c, map[string]interface{}{
			"id":            asset.ID,
			"material_type": assetType,
			"name":          asset.Name,
			"images":        imgList,
		})
		return
	}
	s.syncMaterialIndexAsync(u.CompanyID, u.UserID, assetType, asset.ID)
	handler.SendOKResp(c, map[string]interface{}{
		"id":            asset.ID,
		"material_type": assetType,
	})
}

func (s *svcImpl) detailAssetByType(c *gin.Context, expectedType string) {
	u := entity.GetUserFromCtx(c)
	if u == nil || u.UserID <= 0 {
		handler.SendNormalResp(c, entity.ErrCodeNotLogin, "用户未登录", nil)
		return
	}
	var uri entity.MaterialIDUri
	if err := uri.Valid(c); err != nil {
		handler.SendNormalResp(c, entity.ErrCodeParam, err.Error(), nil)
		return
	}
	asset, err := s.repo.GetAssetForUser(c.Request.Context(), u.UserID, uri.ID)
	if err != nil || asset == nil {
		handler.SendNormalResp(c, entity.ErrCodeNotFound, "素材不存在", nil)
		return
	}
	if expectedType != "" && asset.AssetType != expectedType {
		handler.SendNormalResp(c, entity.ErrCodeNotFound, "素材不存在", nil)
		return
	}
	s.renderAssetDetail(c, asset)
}

func (s *svcImpl) updateAssetByType(c *gin.Context, expectedType string) {
	userID := entity.GetUserIDFromCtx(c)
	if userID <= 0 {
		handler.SendNormalResp(c, entity.ErrCodeNotLogin, "用户未登录", nil)
		return
	}
	var uri entity.MaterialIDUri
	if err := uri.Valid(c); err != nil {
		handler.SendNormalResp(c, entity.ErrCodeParam, err.Error(), nil)
		return
	}
	existing, err := s.repo.GetAssetForUser(c.Request.Context(), userID, uri.ID)
	if err != nil || existing == nil || (expectedType != "" && existing.AssetType != expectedType) {
		handler.SendNormalResp(c, entity.ErrCodeNotFound, "素材不存在", nil)
		return
	}
	var req entity.MaterialUpdateReq
	if err := req.Valid(c); err != nil {
		handler.SendNormalResp(c, entity.ErrCodeParam, err.Error(), nil)
		return
	}

	updates := map[string]interface{}{
		"name":         req.Name,
		"description":  req.Description,
		"index_status": "pending",
	}
	if req.SubType != nil {
		updates["sub_type"] = strings.TrimSpace(*req.SubType)
	}
	if req.Tags != nil {
		cleanTags := make([]string, 0, len(req.Tags))
		for _, t := range req.Tags {
			if s := strings.TrimSpace(t); s != "" {
				cleanTags = append(cleanTags, s)
			}
		}
		b, _ := json.Marshal(cleanTags)
		updates["tags_json"] = string(b)
	}
	if req.Attrs != nil {
		b, _ := json.Marshal(req.Attrs)
		updates["attrs_json"] = string(b)
	}
	if req.ValidFrom != nil {
		updates["valid_from"] = parseDateOpt(*req.ValidFrom)
	}
	if req.ValidTo != nil {
		updates["valid_to"] = parseDateOpt(*req.ValidTo)
	}
	if req.ContractAmount != nil {
		updates["contract_amount"] = parseAmountOpt(*req.ContractAmount)
	}
	if req.ProjectDate != nil {
		updates["project_date"] = parseDateOpt(*req.ProjectDate)
	}

	if err := s.repo.UpdateAssetForUser(c.Request.Context(), userID, uri.ID, updates); err != nil {
		handler.SendNormalResp(c, entity.ErrCodeDBWrite, "更新失败", nil)
		return
	}
	s.syncMaterialIndexAsync(existing.CompanyID, userID, existing.AssetType, uri.ID)
	handler.SendOKResp(c, nil)
}

func (s *svcImpl) deleteAssetByType(c *gin.Context, expectedType string) {
	userID := entity.GetUserIDFromCtx(c)
	if userID <= 0 {
		handler.SendNormalResp(c, entity.ErrCodeNotLogin, "用户未登录", nil)
		return
	}
	var uri entity.MaterialIDUri
	if err := uri.Valid(c); err != nil {
		handler.SendNormalResp(c, entity.ErrCodeParam, err.Error(), nil)
		return
	}
	existing, err := s.repo.GetAssetForUser(c.Request.Context(), userID, uri.ID)
	if err != nil || existing == nil || (expectedType != "" && existing.AssetType != expectedType) {
		handler.SendNormalResp(c, entity.ErrCodeNotFound, "素材不存在", nil)
		return
	}
	fileIDs := s.listMaterialFileIDs(c, uri.ID)
	result, err := s.repo.DeleteMaterialGraphForUser(c.Request.Context(), userID, uri.ID, existing.AssetType)
	if err != nil {
		handler.SendNormalResp(c, entity.ErrCodeDBWrite, "删除失败", nil)
		return
	}
	s.deleteMaterialObjectKeys(c, result.ObjectKeys)
	s.deleteMaterialPreviewCaches(c, uri.ID, fileIDs)
	s.deleteMaterialIndexAsync(existing.CompanyID, userID, existing.AssetType, uri.ID)
	handler.SendOKResp(c, nil)
}

func (s *svcImpl) renderAssetDetail(c *gin.Context, asset *model.MaterialAsset) {
	companyName, _ := s.repo.GetCompanyName(c, asset.CompanyID)
	userName, _ := s.repo.GetUserName(c, asset.UserID)

	files, _ := s.repo.ListMaterialFiles(c, asset.ID)
	images, _ := s.repo.ListMaterialImages(c, asset.ID)

	imageFiles := make([]*entity.MaterialFileItem, 0)
	docFiles := make([]*entity.MaterialFileItem, 0)
	for _, f := range files {
		item := &entity.MaterialFileItem{
			ID: f.ID, MaterialID: f.MaterialID, Name: f.Name, Size: f.Size,
			ObjectKey: f.ObjectKey, SortOrder: f.SortOrder, CreatedTime: f.CreatedAt.Unix(),
		}
		if isImageExt(filepath.Ext(f.Name)) {
			imageFiles = append(imageFiles, item)
		} else {
			docFiles = append(docFiles, item)
		}
	}
	for _, im := range images {
		imageFiles = append(imageFiles, &entity.MaterialFileItem{
			ID: im.ID, MaterialID: im.MaterialID, Name: im.Name, Size: im.Size,
			ObjectKey: im.ObjectKey, SortOrder: im.SortOrder, CreatedTime: im.CreatedAt.Unix(),
			MaterialFileID: im.MaterialFileID, OriginObjectKey: im.OriginObjectKey, EditFlow: im.EditFlow,
		})
	}

	var validFrom, validTo, projectDate, validityStatus string
	if asset.ValidFrom != nil && !asset.ValidFrom.IsZero() {
		validFrom = asset.ValidFrom.Format("2006-01-02")
	}
	if asset.ValidTo != nil && !asset.ValidTo.IsZero() {
		validTo = asset.ValidTo.Format("2006-01-02")
		now := time.Now()
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
		vt := time.Date(asset.ValidTo.Year(), asset.ValidTo.Month(), asset.ValidTo.Day(), 0, 0, 0, 0, time.Local)
		if vt.Before(today) {
			validityStatus = "expired"
		} else if !vt.After(today.AddDate(0, 0, 30)) {
			validityStatus = "expiring_soon"
		} else {
			validityStatus = "valid"
		}
	}
	if asset.ProjectDate != nil && !asset.ProjectDate.IsZero() {
		projectDate = asset.ProjectDate.Format("2006-01-02")
	}

	resp := &entity.MaterialDetailResp{
		ID:             asset.ID,
		Name:           asset.Name,
		Type:           asset.AssetType,
		TypeName:       repoMaterial.AssetTypeLabel(asset.AssetType),
		SubType:        asset.SubType,
		Description:    asset.Description,
		Tags:           repoMaterial.ParseTagsJSON(asset.TagsJSON),
		Attrs:          repoMaterial.ParseAttrsJSON(asset.AttrsJSON),
		ValidFrom:      validFrom,
		ValidTo:        validTo,
		ValidityStatus: validityStatus,
		ContractAmount: asset.ContractAmount,
		ProjectDate:    projectDate,
		OcrStatus:      asset.OcrStatus,
		IndexStatus:    asset.IndexStatus,
		LastError:      asset.LastError,
		UserID:         asset.UserID,
		UserName:       userName,
		CompanyID:      asset.CompanyID,
		CompanyName:    companyName,
		CreatedTime:    asset.CreatedAt.Format("2006-01-02 15:04:05"),
		ImageFiles:     imageFiles,
		DocFiles:       docFiles,
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func normalizeTagsInputToJSON(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var arr []string
	if strings.HasPrefix(raw, "[") {
		if json.Unmarshal([]byte(raw), &arr) == nil {
			clean := make([]string, 0, len(arr))
			for _, t := range arr {
				if s := strings.TrimSpace(t); s != "" {
					clean = append(clean, s)
				}
			}
			b, _ := json.Marshal(clean)
			return string(b)
		}
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；' || r == '、'
	})
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			clean = append(clean, s)
		}
	}
	if len(clean) == 0 {
		return ""
	}
	b, _ := json.Marshal(clean)
	return string(b)
}

func normalizeAttrsInputToJSON(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil || len(m) == 0 {
		return ""
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func parseDateOpt(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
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
	t := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.Local)
	if t.Year() != y || int(t.Month()) != mo || t.Day() != d {
		return nil
	}
	return &t
}

func parseAmountOpt(raw string) *float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	m := contractAmountNumRe.FindStringSubmatch(raw)
	if len(m) < 2 {
		return nil
	}
	cleanNum := strings.ReplaceAll(m[1], ",", "")
	val, err := strconv.ParseFloat(cleanNum, 64)
	if err != nil || val < 0 {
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
