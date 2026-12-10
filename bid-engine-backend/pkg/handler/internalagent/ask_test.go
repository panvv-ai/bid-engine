package internalagent

import (
	"strings"
	"testing"
)

func TestFormatSourceTableMarkdown(t *testing.T) {
	raw := `{"headers":["评分项","分值","标准"],"rows":[["技术方案","40","方案完整"],["类似业绩","20","每项5分"]]}`
	md := formatSourceTableMarkdown(raw)
	if !strings.Contains(md, "| 评分项 | 分值 | 标准 |") {
		t.Fatalf("missing header row: %s", md)
	}
	if !strings.Contains(md, "| 技术方案 | 40 | 方案完整 |") {
		t.Fatalf("missing data row: %s", md)
	}

	matrix := `[["设备名称","数量"],["服务器","4"]]`
	md2 := formatSourceTableMarkdown(matrix)
	if !strings.Contains(md2, "| 设备名称 | 数量 |") || !strings.Contains(md2, "| 服务器 | 4 |") {
		t.Fatalf("unexpected matrix markdown: %s", md2)
	}
}
