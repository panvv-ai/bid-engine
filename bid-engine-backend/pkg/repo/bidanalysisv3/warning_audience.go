package bidanalysisv3

import "strings"

// 告警受众分层：
//   - critical / warning：用户可处理（结果不完整、可重试），计入“未解决告警”并影响项目状态；
//   - info：面向用户的信息提示（如“文档未提供某固定字段”），不计数；
//   - diagnostic：系统自检/降级记录（候选校验剔除、动态字段截断、规则兜底等），
//     用户无法也无需处理，不计数、不影响项目状态，仅在“解析诊断”中折叠展示。
const (
	SeverityCritical   = "critical"
	SeverityWarning    = "warning"
	SeverityInfo       = "info"
	SeverityDiagnostic = "diagnostic"
)

// diagnosticWarningCodes 系统已按规则安全兜底、用户无需处理的告警代码。
// critical（LLM 基础设施异常）不受此表影响，始终保留为用户可处理告警。
var diagnosticWarningCodes = map[string]bool{
	"candidate_validation_failed":         true,
	"dynamic_fields_below_target":         true,
	"dynamic_fields_ranked":               true,
	"dynamic_field_selection_fallback":    true,
	"conflict_resolution_failed":          true,
	"chapter_fallback":                    true,
	"chapter_outline_refine_failed":       true,
	"chapter_extract_partial_enumeration": true,
	"summary_llm_fallback":                true,
	"clause_curation_fallback":            true,
	"insight_fallback":                    true,
}

// IsDiagnosticWarningCode 判断告警代码是否属于系统诊断类。
func IsDiagnosticWarningCode(code string) bool {
	return diagnosticWarningCodes[strings.TrimSpace(code)]
}

// NormalizeWarningSeverity 统一告警级别：诊断类代码（非 critical）降为 diagnostic，空级别回退 warning。
func NormalizeWarningSeverity(code, severity string) string {
	severity = strings.TrimSpace(severity)
	if severity == SeverityCritical {
		return SeverityCritical
	}
	if IsDiagnosticWarningCode(code) {
		return SeverityDiagnostic
	}
	if severity == "" {
		return SeverityWarning
	}
	return severity
}

// IsCountedSeverity 判断该级别是否计入“未解决告警”。
func IsCountedSeverity(severity string) bool {
	severity = strings.TrimSpace(severity)
	return severity != SeverityInfo && severity != SeverityDiagnostic
}

// WarningAudience 返回告警面向的受众：user=用户待办；notice=信息提示；diagnostic=系统诊断。
func WarningAudience(severity string) string {
	switch strings.TrimSpace(severity) {
	case SeverityInfo:
		return "notice"
	case SeverityDiagnostic:
		return "diagnostic"
	default:
		return "user"
	}
}

// uncountedSeverities SQL 过滤用：不计入未解决告警的级别。
var uncountedSeverities = []string{SeverityInfo, SeverityDiagnostic}
