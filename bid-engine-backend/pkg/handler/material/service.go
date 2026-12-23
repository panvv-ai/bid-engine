package material

import (
	"context"
	"sync"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"bid-engine/pkg/repo/agent"
	"bid-engine/pkg/repo/agentclient"
	"bid-engine/pkg/repo/converter"
	"bid-engine/pkg/repo/docling"
	repoLLM "bid-engine/pkg/repo/llm"
	"bid-engine/pkg/repo/material"
	"bid-engine/pkg/repo/oss"
	repoPDF "bid-engine/pkg/repo/pdf"
	repoSysLLM "bid-engine/pkg/repo/sysllm"
	"bid-engine/lib/common/logtool"
)

var (
	instance Service
	once     sync.Once
)

type Service interface {
	Types(c *gin.Context)
	Companies(c *gin.Context)
	Users(c *gin.Context)

	List(c *gin.Context)
	// 统一资产中心接口（material_asset 主表）
	AssetStats(c *gin.Context)
	ListAssets(c *gin.Context)
	AddAsset(c *gin.Context)
	DetailAsset(c *gin.Context)
	UpdateAsset(c *gin.Context)
	DeleteAsset(c *gin.Context)

	// 类型专属路由别名（底层统一委托 material_asset）
	ListQualifications(c *gin.Context)
	ListPerformances(c *gin.Context)
	ListPersonnel(c *gin.Context)
	ListProducts(c *gin.Context)
	ListTemplates(c *gin.Context)
	AddQualification(c *gin.Context)
	DetailQualification(c *gin.Context)
	UpdateQualification(c *gin.Context)
	DeleteQualification(c *gin.Context)
	AddPerformance(c *gin.Context)
	DetailPerformance(c *gin.Context)
	UpdatePerformance(c *gin.Context)
	DeletePerformance(c *gin.Context)
	AddPersonnel(c *gin.Context)
	DetailPersonnel(c *gin.Context)
	UpdatePersonnel(c *gin.Context)
	DeletePersonnel(c *gin.Context)
	AddProduct(c *gin.Context)
	DetailProduct(c *gin.Context)
	UpdateProduct(c *gin.Context)
	DeleteProduct(c *gin.Context)
	AddTemplate(c *gin.Context)
	DetailTemplate(c *gin.Context)
	UpdateTemplate(c *gin.Context)
	DeleteTemplate(c *gin.Context)

	Gallery(c *gin.Context)
	GalleryDelete(c *gin.Context)
	GalleryMove(c *gin.Context)

	GalleryUpload(c *gin.Context)
	AddFile(c *gin.Context)
	DeleteFile(c *gin.Context)
	DownloadFile(c *gin.Context)
	PreviewFile(c *gin.Context)

	EditImage(c *gin.Context)
	DeleteImage(c *gin.Context)

	SortImageFiles(c *gin.Context)
	SortDocFiles(c *gin.Context)

	// OCR 解析相关
	GetOcrResults(c *gin.Context)
	RetryOcr(c *gin.Context)

	// 企业素材向量索引重建（Stage 0）
	RebuildMaterialIndex(c *gin.Context)

	// 供标书生成模块在现场补传或“素材库已更新”重检前同步刷新向量索引
	SyncMaterialIndexNow(ctx context.Context, companyID int32, userID int64, materialType string, materialID int64) error
	SyncUserMaterialsNow(ctx context.Context, companyID int32, userID int64) error
}

type svcImpl struct {
	logger      *zap.SugaredLogger
	repo        material.Service
	oss         oss.Service
	agentModel  agent.Service
	pdf         repoPDF.Service
	llm         repoLLM.Service
	docling     docling.Service
	converter   converter.Service
	sysllm      repoSysLLM.Service
	agentClient agentclient.Client
}

func GetInstance() Service {
	once.Do(func() {
		instance = &svcImpl{
			logger:      logtool.GetLogger().Sugar(),
			repo:        material.GetInstance(),
			oss:         oss.GetInstance(),
			agentModel:  agent.GetInstance(),
			pdf:         repoPDF.GetInstance(),
			llm:         repoLLM.GetInstance(),
			docling:     docling.GetInstance(),
			converter:   converter.GetInstance(),
			sysllm:      repoSysLLM.GetInstance(),
			agentClient: agentclient.GetInstance(),
		}
	})
	return instance
}
