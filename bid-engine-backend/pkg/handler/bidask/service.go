// Package bidask 实现标前评标与问标副驾驶 Go 网关层。
//
// 职责：
//   - JWT 鉴权、资源归属校验（解析项目 / 情报公告）、会话目录持久化（MySQL bid_ask_session）；
//   - 透传用户级 LLM 配置（bid_ask 模块 -> 回退全局 all）与系统级 Embedding 配置；
//   - 流式转发 bid-agent SSE 事件（tool_status / token / citations / action_approval_required / memory_saved / done / error）；
//   - 长期投标偏好与拒投红线管理（代理至 bid-agent AsyncPostgresStore）。
package bidask

import (
	"sync"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"bid-engine/lib/common/logtool"
	"bid-engine/pkg/repo/agentclient"
	askrepo "bid-engine/pkg/repo/bidask"
	"bid-engine/pkg/repo/sysllm"
)

type Service interface {
	ListSessions(c *gin.Context)
	GetSessionMessages(c *gin.Context)
	Chat(c *gin.Context)
	Resume(c *gin.Context)
	DeleteSession(c *gin.Context)
	ListMemories(c *gin.Context)
	UpsertMemory(c *gin.Context)
	DeleteMemory(c *gin.Context)
}

type svcImpl struct {
	logger *zap.SugaredLogger
	repo   *askrepo.Repository
	agent  agentclient.Client
	sysllm sysllm.Service
}

var (
	instance Service
	once     sync.Once
)

func GetInstance() Service {
	once.Do(func() {
		instance = &svcImpl{
			logger: logtool.GetLogger().Sugar(),
			repo:   askrepo.NewRepository(),
			agent:  agentclient.GetInstance(),
			sysllm: sysllm.GetInstance(),
		}
	})
	return instance
}
