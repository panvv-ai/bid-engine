// Package internalagent 承载面向 Python bid-agent 的内部只读/受控写回调接口。
//
// 所有路由仅挂载于 /internal/agent/* 且受 middleware.InternalAgentAuth() 保护，
// 绝不挂载到 /api/* 路由组，确保外部前端代理无法直接访问。
package internalagent

import (
	"sync"

	"github.com/gin-gonic/gin"

	"bid-engine/pkg/handler"
	"bid-engine/pkg/middleware"
)

type Service interface {
	Healthz(c *gin.Context)
	GetReviewTenderClause(c *gin.Context)
	GetReviewFactLedger(c *gin.Context)
	GetAskProjectBrief(c *gin.Context)
	GetAskTenderTables(c *gin.Context)
	GetAskIntelNotice(c *gin.Context)
	ActionAddAnalysisFollow(c *gin.Context)
	ActionCreateBidFromBlueprint(c *gin.Context)
	ActionTriggerIntelParse(c *gin.Context)
}

type svcImpl struct{}

var (
	instance Service
	once     sync.Once
)

func GetInstance() Service {
	once.Do(func() {
		instance = &svcImpl{}
	})
	return instance
}

// Healthz 供 bid-agent 与联调测试验证内部 Token 与租户头透传链路。
func (s *svcImpl) Healthz(c *gin.Context) {
	handler.SendOKResp(c, map[string]any{
		"status":     "ok",
		"company_id": middleware.GetInternalAgentCompanyID(c),
		"user_id":    middleware.GetInternalAgentUserID(c),
	})
}
