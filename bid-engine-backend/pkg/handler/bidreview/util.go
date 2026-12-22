package bidreview

import (
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm/clause"

	"bid-engine/pkg/repo/taskqueue"
)

func jsonMarshal(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func jsonUnmarshal(raw string, out any) error {
	return json.Unmarshal([]byte(raw), out)
}

// gormExprIncr 生成自增表达式（如 attempts = attempts + 1）
func gormExprIncr(column string, delta int) clause.Expr {
	return clause.Expr{SQL: fmt.Sprintf("%s + ?", column), Vars: []interface{}{delta}}
}

// taskqueueEnqueueOpts 入队选项（项目维度锁与用户归属）
func taskqueueEnqueueOpts(userID, projectID int64) taskqueue.EnqueueOpts {
	return taskqueue.EnqueueOpts{UserID: userID, ProjectID: projectID}
}

// parseInt64 字符串转 int64（失败返回 0）
func parseInt64(v string) int64 {
	var n int64
	_, err := fmt.Sscanf(strings.TrimSpace(v), "%d", &n)
	if err != nil {
		return 0
	}
	return n
}
