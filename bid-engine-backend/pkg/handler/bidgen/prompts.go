package bidgen

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"bid-engine/pkg/db/model"
)

// buildGlobalContext 构建生成全局上下文：项目名称 + 招标解析摘要，透传给 bid-agent 父图。
func (s *svcImpl) buildGlobalContext(ctx context.Context, proj *model.BidGenProject) string {
	if proj == nil {
		return ""
	}
	parts := []string{"【项目名称】" + proj.Name}
	if proj.TenderProjectID > 0 {
		if tenderContext, err := s.analysisSvc.GenerationContext(ctx, proj.TenderProjectID); err == nil {
			if trimmed := strings.TrimSpace(tenderContext); trimmed != "" {
				parts = append(parts, "【招标解析摘要】"+truncateRunes(trimmed, 1500))
			}
		}
	}
	return strings.Join(parts, "\n")
}

type bidSourceSnapshotPayload struct {
	Summary     json.RawMessage                  `json:"summary"`
	Fields      []*model.BidAnalysisV3Field      `json:"fields"`
	FieldValues []*model.BidAnalysisV3FieldValue `json:"field_values"`
	Clauses     []*model.BidAnalysisV3Clause     `json:"clauses"`
}

func (s *svcImpl) loadSourceSnapshot(ctx context.Context, bidProjectID int64) (*bidSourceSnapshotPayload, error) {
	record, err := s.repo.GetSourceSnapshot(ctx, bidProjectID)
	if err != nil {
		return nil, err
	}
	var payload bidSourceSnapshotPayload
	if err := json.Unmarshal([]byte(record.SnapshotJSON), &payload); err != nil {
		return nil, fmt.Errorf("解析投标书来源快照失败: %w", err)
	}
	return &payload, nil
}
