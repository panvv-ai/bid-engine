package model

import "time"

// BidAnalysisV3AgentTrace 招标解析 V3 深度洞察 AI 执行过程轨迹
type BidAnalysisV3AgentTrace struct {
	ID         int64     `gorm:"column:id;primaryKey;autoIncrement:true" json:"id"`
	ProjectID  int64     `gorm:"column:project_id;not null" json:"project_id"`
	RunID      int64     `gorm:"column:run_id;not null" json:"run_id"`
	Stage      string    `gorm:"column:stage;not null;default:content_consolidating" json:"stage"`
	StepKey    string    `gorm:"column:step_key;not null" json:"step_key"`
	Node       string    `gorm:"column:node;not null" json:"node"`
	ToolName   string    `gorm:"column:tool_name;not null" json:"tool_name"`
	Title      string    `gorm:"column:title;not null" json:"title"`
	Status     string    `gorm:"column:status;not null;default:running" json:"status"`
	DetailJSON string    `gorm:"column:detail_json" json:"detail_json"`
	CreatedAt  time.Time `gorm:"column:created_at;not null" json:"created_at"`
	UpdatedAt  time.Time `gorm:"column:updated_at;not null" json:"updated_at"`
}

func (*BidAnalysisV3AgentTrace) TableName() string { return "bid_analysis_v3_agent_trace" }
