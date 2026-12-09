package middleware

import (
	"crypto/subtle"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	skbcfg "bid-engine/pkg/config"
	"bid-engine/pkg/entity"
	"bid-engine/pkg/handler"
)

const (
	internalAgentCompanyKey = "_internal_agent_company_id"
	internalAgentUserKey    = "_internal_agent_user_id"
)

// InternalAgentAuth 校验来自 Python bid-agent 的内部回调请求。
//
// 安全约束：
//   - 路由仅挂在 /internal/agent/*，不暴露给前端 /api/* 代理；
//   - 未配置 internal_token 时 fail-closed 拒绝所有请求；
//   - 采用常量时间比对校验 X-Internal-Token，并提取 X-Company-ID / X-User-ID 注入上下文。
func InternalAgentAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		expected := resolveInternalAgentToken()
		if expected == "" {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
				"code":    entity.ErrCodeNoAuth,
				"message": "internal agent token is not configured",
			})
			return
		}
		got := strings.TrimSpace(c.GetHeader("X-Internal-Token"))
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
			handler.SendNormalResp(c, entity.ErrCodeNoAuth, "invalid internal agent token", nil)
			c.Abort()
			return
		}

		if rawCID := strings.TrimSpace(c.GetHeader("X-Company-ID")); rawCID != "" {
			if cid, err := strconv.ParseInt(rawCID, 10, 64); err == nil && cid > 0 {
				c.Set(internalAgentCompanyKey, cid)
			}
		}
		if rawUID := strings.TrimSpace(c.GetHeader("X-User-ID")); rawUID != "" {
			if uid, err := strconv.ParseInt(rawUID, 10, 64); err == nil && uid > 0 {
				c.Set(internalAgentUserKey, uid)
			}
		}
		c.Next()
	}
}

// GetInternalAgentCompanyID 获取内部回调头注入的公司 ID。
func GetInternalAgentCompanyID(c *gin.Context) int64 {
	if c == nil {
		return 0
	}
	v, ok := c.Get(internalAgentCompanyKey)
	if !ok {
		return 0
	}
	id, _ := v.(int64)
	return id
}

// GetInternalAgentUserID 获取内部回调头注入的用户 ID。
func GetInternalAgentUserID(c *gin.Context) int64 {
	if c == nil {
		return 0
	}
	v, ok := c.Get(internalAgentUserKey)
	if !ok {
		return 0
	}
	id, _ := v.(int64)
	return id
}

func resolveInternalAgentToken() string {
	if v := strings.TrimSpace(os.Getenv("BID_AGENT_INTERNAL_TOKEN")); v != "" {
		return v
	}
	return strings.TrimSpace(skbcfg.Get("bid_agent.internal_token"))
}
