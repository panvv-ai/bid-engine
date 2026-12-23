package material

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"bid-engine/pkg/db/model"
	"bid-engine/pkg/entity"
	"bid-engine/pkg/handler"
	"bid-engine/pkg/repo/docling"
	repoLLM "bid-engine/pkg/repo/llm"
	repoMaterial "bid-engine/pkg/repo/material"
)

const llmFeatOcrExtract = "material_ocr_extract"

// ocrTarget 统一描述待 Docling OCR 解析的素材附件（既包含文档表，也包含直接上传的图片表）。
type ocrTarget struct {
	FileID    int64 // 文档表用正 ID，直接上传图片用 -image.ID 区分
	Name      string
	ObjectKey string
}

// startAsyncOcr 脱离当前 HTTP 请求生命周期，在独立后台上下文中异步执行 Docling OCR 与结构化提取。
func (s *svcImpl) startAsyncOcr(c *gin.Context, materialID int64, materialType string) {
	if c == nil || materialID <= 0 {
		return
	}
	userID := entity.GetUserIDFromCtx(c)
	rid := entity.GetRequestIDForGo(c)
	ac := c.Copy()

	go func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()

		if rid != "" {
			entity.SetRequestID(ac, rid)
		}
		if ac.Request != nil {
			ac.Request = ac.Request.Clone(bgCtx)
		} else {
			req, _ := http.NewRequestWithContext(bgCtx, http.MethodGet, "/", nil)
			ac.Request = req
		}

		s.runMaterialOcr(ac, bgCtx, userID, materialID, materialType, false, true)
	}()
}

// runMaterialOcr 对资质/业绩下的全部文档与直接上传图片执行 Docling 中文 OCR + LLM 结构化提取，
// 产物持久化到 MySQL material_ocr_result；
//   - clearExisting=true：重跑前精准清理对应附件的旧 OCR 记录（用于重试与单条重建）；
//   - triggerVectorSync=true：OCR 完成后自动异步推送最新文本与结构化字段到 bid-agent 向量索引。
func (s *svcImpl) runMaterialOcr(
	c *gin.Context,
	ctx context.Context,
	userID, materialID int64,
	materialType string,
	clearExisting bool,
	triggerVectorSync bool,
) {
	log := s.logger.With(entity.Ctx(c)...)

	var (
		mt          = strings.TrimSpace(materialType)
		description string
		companyID   int32
	)
	if mt != "" {
		snap, err := s.repo.GetMaterialIndexSnapshot(ctx, mt, materialID)
		if err != nil || snap == nil {
			log.Warnw("OCR: 按类型加载素材失败", "material_type", mt, "material_id", materialID, "err", err)
			return
		}
		description = snap.Description
		companyID = snap.CompanyID
		if snap.UserID > 0 {
			userID = snap.UserID
		}
	} else {
		summary, err := s.repo.LookupMaterialForUser(ctx, userID, materialID)
		if err != nil || summary == nil {
			log.Warnw("OCR: 素材不存在", "material_id", materialID, "err", err)
			return
		}
		mt = summary.Type
		description = summary.Description
		companyID = summary.CompanyID
	}

	// 模板素材不做 OCR
	if mt == "template" {
		return
	}

	targets := make([]ocrTarget, 0)
	if files, err := s.repo.ListMaterialFiles(c, materialID); err == nil {
		for _, f := range files {
			if f == nil || strings.TrimSpace(f.ObjectKey) == "" {
				continue
			}
			targets = append(targets, ocrTarget{
				FileID:    f.ID,
				Name:      strings.TrimSpace(f.Name),
				ObjectKey: strings.TrimSpace(f.ObjectKey),
			})
		}
	}
	// 直接上传的图片存放在 material_image_info（MaterialFileID == 0），必须纳入 Docling OCR
	if images, err := s.repo.ListMaterialImages(c, materialID); err == nil {
		for _, im := range images {
			if im == nil || im.MaterialFileID != 0 || strings.TrimSpace(im.ObjectKey) == "" {
				continue
			}
			name := strings.TrimSpace(im.Name)
			if filepath.Ext(name) == "" {
				name = filepath.Base(im.ObjectKey)
			}
			targets = append(targets, ocrTarget{
				FileID:    -im.ID,
				Name:      name,
				ObjectKey: strings.TrimSpace(im.ObjectKey),
			})
		}
	}
	if len(targets) == 0 {
		log.Infow("OCR: 素材下无待解析文档或图片", "material_type", mt, "material_id", materialID)
		return
	}

	if clearExisting {
		targetFileIDs := make([]int64, 0, len(targets))
		for _, t := range targets {
			targetFileIDs = append(targetFileIDs, t.FileID)
		}
		if err := s.repo.DeleteOcrResultsByFileIDs(ctx, materialID, targetFileIDs); err != nil {
			log.Warnw("OCR: 清理旧记录失败（继续执行）", "material_id", materialID, "err", err)
		}
	}

	_ = s.repo.UpdateAssetSystemFields(ctx, materialID, map[string]interface{}{"ocr_status": "processing"})
	anyOK := false
	lastErr := ""
	for _, t := range targets {
		if err := s.processOneOcrTarget(c, ctx, userID, materialID, mt, description, t); err != nil {
			log.Warnw("OCR: 单文件处理失败", "material_id", materialID, "file_id", t.FileID, "name", t.Name, "err", err)
			lastErr = err.Error()
		} else {
			anyOK = true
		}
	}
	if anyOK {
		_ = s.repo.UpdateAssetSystemFields(ctx, materialID, map[string]interface{}{"ocr_status": "done", "last_error": ""})
	} else if lastErr != "" {
		_ = s.repo.UpdateAssetSystemFields(ctx, materialID, map[string]interface{}{"ocr_status": "failed", "last_error": lastErr})
	}

	if triggerVectorSync {
		// OCR 与结构化提取完成后，重新推送富化后的文本/结构化字段/标签到 bid-agent 向量索引
		s.syncMaterialIndexAsync(companyID, userID, mt, materialID)
	}
}

func (s *svcImpl) processOneOcrTarget(
	c *gin.Context,
	ctx context.Context,
	userID int64,
	materialID int64,
	materialType string,
	description string,
	target ocrTarget,
) error {
	log := s.logger.With(entity.Ctx(c)...)

	// 1. 创建 pending 记录
	rec := &model.MaterialOcrResult{
		MaterialID: materialID,
		FileID:     target.FileID,
		Status:     "pending",
	}
	if err := s.repo.CreateOcrResult(c, rec); err != nil {
		return fmt.Errorf("创建 OCR 记录失败: %w", err)
	}

	// 2. 下载原文件（文档或图片）
	if err := os.MkdirAll("./tmp", 0o777); err != nil {
		return fmt.Errorf("创建临时目录失败: %w", err)
	}
	ext := strings.ToLower(filepath.Ext(target.Name))
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(target.ObjectKey))
	}
	localFile := fmt.Sprintf("./tmp/ocr-%d-%d-%d%s", materialID, rec.ID, time.Now().UnixNano(), ext)
	defer func() { _ = os.Remove(localFile) }()

	if err := s.oss.Get(ctx, target.ObjectKey, localFile); err != nil {
		_ = s.repo.UpdateOcrResult(c, rec.ID, map[string]interface{}{
			"status": "failed", "error_message": fmt.Sprintf("下载文件失败: %v", err),
		})
		return fmt.Errorf("下载文件失败: %w", err)
	}

	// 3. 更新状态为 processing
	_ = s.repo.UpdateOcrResult(c, rec.ID, map[string]interface{}{"status": "processing"})

	// 3.5 老旧 .doc 格式先经 doc-converter 转为 PDF 再交给 Docling
	parseFile := localFile
	if ext == ".doc" && s.converter != nil {
		pdfPath, convErr := s.converter.ConvertToPDF(ctx, localFile)
		if convErr != nil {
			errMsg := fmt.Sprintf("DOC 转 PDF 失败: %v", convErr)
			_ = s.repo.UpdateOcrResult(c, rec.ID, map[string]interface{}{
				"status": "failed", "error_message": errMsg,
			})
			return errors.New(errMsg)
		}
		defer func() { _ = os.Remove(pdfPath) }()
		parseFile = pdfPath
	}

	// 4. Docling 解析（开启中文 OCR，支持 PDF / DOCX / JPG / PNG）
	ocrOpts := s.buildDoclingOcrOpts()
	result, err := s.docling.Parse(ctx, parseFile, ocrOpts)
	if err != nil || result == nil {
		errMsg := fmt.Sprintf("Docling 解析失败: %v", err)
		_ = s.repo.UpdateOcrResult(c, rec.ID, map[string]interface{}{
			"status": "failed", "error_message": errMsg,
		})
		return errors.New(errMsg)
	}

	// 5. 存储原始解析结果
	rawJSON, _ := json.Marshal(result.JSON)
	rawText := strings.TrimSpace(result.Text)
	if rawText == "" {
		rawText = strings.TrimSpace(result.Markdown)
	}
	updates := map[string]interface{}{
		"ocr_raw_text": rawText,
		"ocr_raw_json": string(rawJSON),
	}
	_ = s.repo.UpdateOcrResult(c, rec.ID, updates)

	// 5.5 仅认用户 LLM 配置：提取前先做存在性检查，未配置则写入原因并标记完成（保留 OCR 原文供向量化）
	llmCtx := repoLLM.WithUserID(ctx, userID)
	if err := s.llm.LlmConfigExist(llmCtx, repoLLM.ModuleMaterial); err != nil {
		_, msg := repoLLM.LLMErrorMeta(err)
		_ = s.repo.UpdateOcrResult(c, rec.ID, map[string]interface{}{
			"status":        "done",
			"error_message": msg,
		})
		log.Warnw("OCR: 跳过 LLM 结构化提取（用户未配置素材库 LLM）", "ocr_id", rec.ID, "err", err)
		return nil
	}

	// 6. LLM 结构化提取
	if rawText != "" {
		fields, labels, err := s.extractStructuredFields(ctx, userID, materialType, description, rawText)
		if err != nil {
			log.Warnw("OCR: LLM 提取失败", "ocr_id", rec.ID, "err", err)
		}
		sfJSON, _ := json.Marshal(fields)
		_ = s.repo.UpdateOcrResult(c, rec.ID, map[string]interface{}{
			"structured_fields": string(sfJSON),
			"labels":            strings.Join(labels, ","),
			"status":            "done",
		})
		// 自动回填 material_asset 中用户未填写的空白结构化字段（绝不覆盖用户手动输入）
		s.backfillAssetFromOcr(ctx, userID, materialID, materialType, fields, labels)
	} else {
		_ = s.repo.UpdateOcrResult(c, rec.ID, map[string]interface{}{"status": "done"})
	}

	return nil
}

func (s *svcImpl) buildDoclingOcrOpts() *docling.ParseOptions {
	doOCR := true
	return &docling.ParseOptions{
		DoOCR:   &doOCR,
		OCRLang: []string{"zh"},
	}
}

func (s *svcImpl) extractStructuredFields(
	parentCtx context.Context,
	userID int64,
	mt string,
	desc string,
	rawText string,
) (map[string]interface{}, []string, error) {
	if rawText == "" {
		return map[string]interface{}{}, []string{}, nil
	}

	text := rawText
	if len([]rune(text)) > 15000 {
		text = string([]rune(text)[:15000])
	}

	var sp, schemaHint string
	switch mt {
	case "qualification":
		sp = "你是一个企业资质信息提取专家。从OCR识别文本中提取资质证书的结构化信息。"
		schemaHint = `{cert_type:"", cert_number:"", holder_name:"", issuing_authority:"", cert_level:"", valid_from:"YYYY-MM-DD", valid_to:"YYYY-MM-DD", scope:""}, 以及 labels: ["关键词1","关键词2"]`
	case "performance":
		sp = "你是一个企业业绩信息提取专家。从OCR识别文本中提取项目业绩合同/验收证明的结构化信息。"
		schemaHint = `{project_name:"", client_name:"", industry:"", contract_amount:"", sign_date:"YYYY-MM-DD", accept_date:"YYYY-MM-DD", summary:""}, 以及 labels: ["关键词1","关键词2"]`
	case "personnel":
		sp = "你是一个投标核心人员资料提取专家。从简历、职称证、执业资格证或社保证明OCR文本中提取结构化信息。"
		schemaHint = `{person_name:"", role:"", title:"", certificates:[], education:"", major:"", work_years:"", social_security_status:"", valid_to:"YYYY-MM-DD", resume_summary:""}, 以及 labels: ["关键词1","关键词2"]`
	case "product":
		sp = "你是一个投标产品设备与知识产权证明提取专家。从产品彩页、软件著作权、发明专利、CMA/CNAS检测报告或原厂授权函OCR文本中提取结构化信息。"
		schemaHint = `{sub_type:"", brand:"", model:"", cert_no:"", test_org:"", manufacturer:"", valid_from:"YYYY-MM-DD", valid_to:"YYYY-MM-DD", spec_summary:""}, 以及 labels: ["关键词1","关键词2"]`
	default:
		sp = "你是一个投标素材信息提取专家。从OCR识别文本中提取结构化关键信息。"
		schemaHint = `{title:"", summary:"", valid_to:"YYYY-MM-DD"}, 以及 labels: ["关键词1","关键词2"]`
	}

	descHint := ""
	if desc != "" {
		descHint = fmt.Sprintf("\n用户提供的描述: %s\n", desc)
	}

	prompt := fmt.Sprintf("请从以下文本中提取%s结构化字段。\n%s\n文本内容:\n%s\n\n输出格式: JSON，包含 fields: {%s}", mt, descHint, text, schemaHint)
	temp := 0.1
	req := &repoLLM.ChatRequest{System: sp, Prompt: prompt, Temperature: &temp}
	ctx, cancel := context.WithTimeout(parentCtx, 5*time.Minute)
	defer cancel()
	ctx = repoLLM.WithUserID(ctx, userID)

	res, err := s.llm.ChatOnceByFeature(ctx, llmFeatOcrExtract, req)
	if err != nil {
		return nil, nil, err
	}
	if res == nil || strings.TrimSpace(res.Content) == "" {
		return map[string]interface{}{}, []string{}, nil
	}

	var parsed struct {
		Fields map[string]interface{} `json:"fields"`
		Labels []string               `json:"labels"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.Content)), &parsed); err != nil {
		return map[string]interface{}{"raw": res.Content}, []string{}, nil
	}
	return parsed.Fields, parsed.Labels, nil
}

// GetOcrResults 获取素材的所有 OCR 解析结果
func (s *svcImpl) GetOcrResults(c *gin.Context) {
	materialID, err := strconv.ParseInt(c.Query("material_id"), 10, 64)
	if err != nil || materialID <= 0 {
		handler.SendNormalResp(c, entity.ErrCodeParam, "material_id 不能为空", nil)
		return
	}
	if _, err := s.repo.LookupMaterialForUser(c.Request.Context(), entity.GetUserIDFromCtx(c), materialID); err != nil {
		handler.SendNormalResp(c, entity.ErrCodeNotFound, "素材不存在", nil)
		return
	}
	results, err := s.repo.GetOcrResultByMaterialID(c, materialID)
	if err != nil {
		handler.SendNormalResp(c, entity.ErrCodeDBRead, "查询失败", nil)
		return
	}
	if results == nil {
		results = []*model.MaterialOcrResult{}
	}
	handler.SendOKResp(c, results)
}

// RetryOcr 手动重试 OCR（支持可选 ?type=qualification|performance 避免跨表同 ID 冲突）
func (s *svcImpl) RetryOcr(c *gin.Context) {
	materialID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || materialID <= 0 {
		handler.SendNormalResp(c, entity.ErrCodeParam, "id 不能为空", nil)
		return
	}
	materialType := strings.TrimSpace(c.Query("type"))
	if _, err := s.repo.LookupMaterialForUser(c.Request.Context(), entity.GetUserIDFromCtx(c), materialID); err != nil {
		handler.SendNormalResp(c, entity.ErrCodeNotFound, "素材不存在", nil)
		return
	}
	// 清除旧数据，重新开始
	if err := s.repo.DeleteOcrResultsByMaterialID(c, materialID); err != nil {
		handler.SendNormalResp(c, entity.ErrCodeDBWrite, "清理旧OCR结果失败", nil)
		return
	}
	s.startAsyncOcr(c, materialID, materialType)
	handler.SendOKResp(c, nil)
}

// backfillAssetFromOcr 将 OCR 提取的结构化字段回填至 material_asset 中空白的字段，绝不覆盖用户已手工录入的值。
func (s *svcImpl) backfillAssetFromOcr(
	ctx context.Context,
	userID, materialID int64,
	assetType string,
	fields map[string]interface{},
	labels []string,
) {
	if materialID <= 0 || (len(fields) == 0 && len(labels) == 0) {
		return
	}
	asset, err := s.repo.GetAssetForUser(ctx, userID, materialID)
	if err != nil || asset == nil {
		return
	}
	updates := map[string]interface{}{}

	// 1. 回填 sub_type（若用户未选）
	if strings.TrimSpace(asset.SubType) == "" {
		for _, k := range []string{"sub_type", "cert_type", "role", "industry"} {
			if v := strings.TrimSpace(stringifyValue(fields[k])); v != "" {
				updates["sub_type"] = v
				break
			}
		}
	}

	// 2. 回填有效期 valid_from / valid_to
	if asset.ValidFrom == nil {
		if t := parseDateOpt(stringifyValue(fields["valid_from"])); t != nil {
			updates["valid_from"] = t
		}
	}
	if asset.ValidTo == nil {
		if t := parseDateOpt(stringifyValue(fields["valid_to"])); t != nil {
			updates["valid_to"] = t
		}
	}

	// 3. 回填业绩金额与项目日期
	if asset.ContractAmount == nil {
		if amt := parseAmountOpt(stringifyValue(fields["contract_amount"])); amt != nil && *amt > 0 {
			updates["contract_amount"] = amt
		}
	}
	if asset.ProjectDate == nil {
		for _, k := range []string{"sign_date", "accept_date", "completion_date", "project_date"} {
			if t := parseDateOpt(stringifyValue(fields[k])); t != nil {
				updates["project_date"] = t
				break
			}
		}
	}

	// 4. 合并 tags_json（去重追加）
	if len(labels) > 0 {
		existingTags := repoMaterial.ParseTagsJSON(asset.TagsJSON)
		seen := make(map[string]bool, len(existingTags))
		mergedTags := make([]string, 0, len(existingTags)+len(labels))
		for _, t := range existingTags {
			t = strings.TrimSpace(t)
			if t != "" && !seen[t] {
				seen[t] = true
				mergedTags = append(mergedTags, t)
			}
		}
		for _, t := range labels {
			t = strings.TrimSpace(t)
			if t != "" && !seen[t] {
				seen[t] = true
				mergedTags = append(mergedTags, t)
			}
		}
		if len(mergedTags) > len(existingTags) {
			b, _ := json.Marshal(mergedTags)
			updates["tags_json"] = string(b)
		}
	}

	// 5. 合并 attrs_json（仅补充空白 key，保留用户已填字段）
	if len(fields) > 0 {
		existingAttrs := repoMaterial.ParseAttrsJSON(asset.AttrsJSON)
		if existingAttrs == nil {
			existingAttrs = map[string]any{}
		}
		changed := false
		for k, v := range fields {
			if v == nil || strings.TrimSpace(stringifyValue(v)) == "" {
				continue
			}
			if cur, exists := existingAttrs[k]; !exists || strings.TrimSpace(stringifyValue(cur)) == "" {
				existingAttrs[k] = v
				changed = true
			}
		}
		if changed {
			b, _ := json.Marshal(existingAttrs)
			updates["attrs_json"] = string(b)
		}
	}

	if len(updates) > 0 {
		if err := s.repo.UpdateAssetSystemFields(ctx, materialID, updates); err != nil {
			s.logger.Warnw("OCR 回填资产结构化字段失败", "material_id", materialID, "asset_type", assetType, "err", err)
		}
	}
}
