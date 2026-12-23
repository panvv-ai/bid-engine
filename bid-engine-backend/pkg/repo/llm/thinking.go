package llm

import (
	"errors"
	"net/http"
	"strings"
	"sync"

	skbcfg "bid-engine/pkg/config"
)

// unsupportedThinkingEndpoints 进程内缓存明确拒绝思考控制参数（HTTP 400/422）的 (endpoint, model)，
// 避免未知或严格校验的代理网关反复报错。
var unsupportedThinkingEndpoints sync.Map // key: "endpoint|model" -> struct{}

func thinkingTieringEnabled() bool {
	raw := strings.ToLower(strings.TrimSpace(skbcfg.Get("properties.llm_thinking_tiering")))
	return raw != "false" && raw != "0" && raw != "off"
}

func thinkingSupportKey(endpoint, model string) string {
	return strings.TrimRight(strings.TrimSpace(endpoint), "/") + "|" + strings.ToLower(strings.TrimSpace(model))
}

func isThinkingParamUnsupported(endpoint, model string) bool {
	_, ok := unsupportedThinkingEndpoints.Load(thinkingSupportKey(endpoint, model))
	return ok
}

func markThinkingParamUnsupported(endpoint, model string) {
	unsupportedThinkingEndpoints.Store(thinkingSupportKey(endpoint, model), struct{}{})
}

// resolveThinkingExtra 根据厂商端点与模型名称，将抽象 ThinkingMode 映射为对应接口参数。
// 对未知通用网关返回 nil，绝不向不认识的提供方注入陌生字段。
func resolveThinkingExtra(baseURL, model, mode string) map[string]any {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != ThinkingOff && mode != ThinkingLow {
		return nil
	}
	if !thinkingTieringEnabled() {
		return nil
	}
	base := strings.ToLower(strings.TrimSpace(baseURL))
	m := strings.ToLower(strings.TrimSpace(model))

	// 1. 阿里云百炼 DashScope / 硅基流动等 OpenAI 兼容网关（支持 enable_thinking=false）
	if strings.Contains(base, "dashscope") || strings.Contains(base, "siliconflow") {
		if mode == ThinkingOff {
			return map[string]any{"enable_thinking": false}
		}
		return map[string]any{"enable_thinking": true, "thinking_budget": 1024}
	}

	// 2. 智谱 BigModel / 火山引擎方舟 Ark（支持 thinking: {"type": "disabled"}）
	if strings.Contains(base, "bigmodel.cn") || strings.Contains(base, "volces.com") {
		if mode == ThinkingOff {
			return map[string]any{"thinking": map[string]any{"type": "disabled"}}
		}
		return nil
	}

	// 3. OpenAI 推理系列模型（o1 / o3 / o4 / gpt-5）
	if strings.Contains(base, "api.openai.com") || strings.HasPrefix(m, "o1") || strings.HasPrefix(m, "o3") || strings.HasPrefix(m, "o4") || strings.HasPrefix(m, "gpt-5") {
		return map[string]any{"reasoning_effort": "low"}
	}

	// 4. 其它网关上明确部署的 Qwen3 / GLM-5 / GLM-4.5 混合思考模型
	if strings.Contains(m, "qwen3") || strings.Contains(m, "glm-5") || strings.Contains(m, "glm-4.5") {
		if mode == ThinkingOff {
			return map[string]any{"enable_thinking": false}
		}
	}
	return nil
}

// isThinkingParamRejection 判断错误是否为提供方对思考参数的确定性 400/422 拒绝。
func isThinkingParamRejection(err error) bool {
	var httpErr *httpStatusError
	if !errors.As(err, &httpErr) {
		return false
	}
	if httpErr.Status != http.StatusBadRequest && httpErr.Status != http.StatusUnprocessableEntity {
		return false
	}
	body := strings.ToLower(httpErr.Body)
	for _, marker := range []string{"enable_thinking", "thinking", "reasoning_effort", "unknown field", "extra_forbidden", "unexpected", "invalid parameter"} {
		if strings.Contains(body, marker) {
			return true
		}
	}
	return false
}
