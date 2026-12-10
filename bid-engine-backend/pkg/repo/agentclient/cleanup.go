package agentclient

import (
	"context"
	"time"
)

// RetryBestEffort 对外部派生资源清理（bid-agent / MinIO）执行短超时退避重试。
//
// 业务主库 MySQL 事务成功后调用：不阻断主删除流程，但尽最大努力避免瞬时网络抖动
// 导致的派生索引 / Checkpointer / 对象存储残留。
func RetryBestEffort(
	ctx context.Context,
	attempts int,
	baseBackoff time.Duration,
	fn func(context.Context) error,
) error {
	if attempts <= 0 {
		attempts = 3
	}
	if baseBackoff <= 0 {
		baseBackoff = 300 * time.Millisecond
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		if ctx.Err() != nil {
			if lastErr != nil {
				return lastErr
			}
			return ctx.Err()
		}
		if err := fn(ctx); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i == attempts-1 {
			break
		}
		wait := baseBackoff * time.Duration(1<<i)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return lastErr
		case <-timer.C:
		}
	}
	return lastErr
}
