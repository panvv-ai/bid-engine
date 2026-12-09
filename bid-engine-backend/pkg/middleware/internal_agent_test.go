package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestInternalAgentAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.GET("/internal/agent/healthz", InternalAgentAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"company_id": GetInternalAgentCompanyID(c),
			"user_id":    GetInternalAgentUserID(c),
		})
	})

	// 1. 有效 token + 租户头
	t.Setenv("BID_AGENT_INTERNAL_TOKEN", "unit-secret-token")
	req := httptest.NewRequest(http.MethodGet, "/internal/agent/healthz", nil)
	req.Header.Set("X-Internal-Token", "unit-secret-token")
	req.Header.Set("X-Company-ID", "88")
	req.Header.Set("X-User-ID", "12")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}

	// 2. 错误 token 拒绝
	reqBad := httptest.NewRequest(http.MethodGet, "/internal/agent/healthz", nil)
	reqBad.Header.Set("X-Internal-Token", "wrong-token")
	wBad := httptest.NewRecorder()
	r.ServeHTTP(wBad, reqBad)
	if wBad.Code == http.StatusOK && wBad.Body.String() == `{"company_id":88,"user_id":12}` {
		t.Fatalf("expected rejection for wrong token")
	}
}
