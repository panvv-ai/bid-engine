package model

import "time"

const TableNameBidGenAgentTrace = "bid_gen_agent_trace"

// BidGenAgentTrace 标书生成 Agent 推理与工具调用轨迹（无外键，由应用层维护关联）
type BidGenAgentTrace struct {
	ID           int64     `gorm:"column:id;primaryKey;autoIncrement:true" json:"id"`
	ProjectID    int64     `gorm:"column:project_id;not null" json:"projectId"`
	TaskID       int64     `gorm:"column:task_id;not null" json:"taskId"`
	OutlineID    int64     `gorm:"column:outline_id;not null;default:0" json:"outlineId"`
	ChapterTitle string    `gorm:"column:chapter_title;not null;default:''" json:"chapterTitle"`
	StepKey      string    `gorm:"column:step_key;not null;default:''" json:"stepKey"`
	Node         string    `gorm:"column:node;not null;default:''" json:"node"`
	ToolName     string    `gorm:"column:tool_name;not null;default:''" json:"toolName"`
	Title        string    `gorm:"column:title;not null;default:''" json:"title"`
	Status       string    `gorm:"column:status;not null;default:running" json:"status"`
	DetailJSON   string    `gorm:"column:detail_json" json:"detailJson"`
	CreatedAt    time.Time `gorm:"column:created_at;not null;default:CURRENT_TIMESTAMP" json:"createdAt"`
	UpdatedAt    time.Time `gorm:"column:updated_at;not null;default:CURRENT_TIMESTAMP" json:"updatedAt"`
}

func (*BidGenAgentTrace) TableName() string {
	return TableNameBidGenAgentTrace
}
