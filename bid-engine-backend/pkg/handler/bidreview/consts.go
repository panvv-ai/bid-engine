package bidreview

import bidreviewRepo "bid-engine/pkg/repo/bidreview"

// ================================================================
// 维度 / 结论 / 状态常量在业务层的短别名（常量真源在 repo 层）
// ================================================================

const (
	DimensionCompliance      = bidreviewRepo.DimensionCompliance
	DimensionConsistency     = bidreviewRepo.DimensionConsistency
	DimensionCompleteness    = bidreviewRepo.DimensionCompleteness
	DimensionCompetitiveness = bidreviewRepo.DimensionCompetitiveness
	DimensionFormat          = bidreviewRepo.DimensionFormat

	RiskTierBlocker   = bidreviewRepo.RiskTierBlocker
	RiskTierDeduction = bidreviewRepo.RiskTierDeduction
	RiskTierAdvisory  = bidreviewRepo.RiskTierAdvisory

	SealReadinessBlocked = bidreviewRepo.SealReadinessBlocked
	SealReadinessCaution = bidreviewRepo.SealReadinessCaution
	SealReadinessReady   = bidreviewRepo.SealReadinessReady

	FindingPass     = bidreviewRepo.FindingPass
	FindingWarning  = bidreviewRepo.FindingWarning
	FindingError    = bidreviewRepo.FindingError
	FindingNA       = bidreviewRepo.FindingNA
	FindingNotFound = bidreviewRepo.FindingNotFound

	CheckPending   = bidreviewRepo.CheckPending
	CheckConfirmed = bidreviewRepo.CheckConfirmed
	CheckRejected  = bidreviewRepo.CheckRejected

	HITLStatusNone         = bidreviewRepo.HITLStatusNone
	HITLStatusWaitingInput = bidreviewRepo.HITLStatusWaitingInput
	HITLStatusResumed      = bidreviewRepo.HITLStatusResumed

	RemediationTodo    = bidreviewRepo.RemediationTodo
	RemediationDoing   = bidreviewRepo.RemediationDoing
	RemediationDone    = bidreviewRepo.RemediationDone
	RemediationIgnored = bidreviewRepo.RemediationIgnored

	SourcePreset      = bidreviewRepo.SourcePreset
	SourceAnalysis    = bidreviewRepo.SourceAnalysis
	SourceRule        = bidreviewRepo.SourceRule
	SourceUser        = bidreviewRepo.SourceUser
	SourceFormat      = bidreviewRepo.SourceFormat
	SourceConsistency = bidreviewRepo.SourceConsistency
)

// Dimensions 维度展示顺序
var Dimensions = bidreviewRepo.Dimensions
