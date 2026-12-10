package bidask

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"bid-engine/lib/common/storage"
	"bid-engine/pkg/db/model"
)

// Repository 管理 MySQL bid_ask_session 轻量会话目录表。
type Repository struct {
	db *gorm.DB
}

func NewRepository() *Repository {
	return &Repository{db: storage.GetDB()}
}

func (r *Repository) DB() *gorm.DB {
	return r.db
}

func (r *Repository) ListSessions(
	ctx context.Context,
	userID int64,
	scopeType string,
	scopeID int64,
	limit int,
) ([]*model.BidAskSession, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	q := r.db.WithContext(ctx).Where("user_id = ?", userID)
	if scopeType != "" {
		q = q.Where("scope_type = ?", scopeType)
	}
	if scopeID > 0 {
		q = q.Where("scope_id = ?", scopeID)
	}
	var items []*model.BidAskSession
	if err := q.Order("update_time DESC, id DESC").Limit(limit).Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *Repository) GetSessionByID(ctx context.Context, userID int64, sessionID string) (*model.BidAskSession, error) {
	var item model.BidAskSession
	if err := r.db.WithContext(ctx).
		Where("session_id = ? AND user_id = ?", strings.TrimSpace(sessionID), userID).
		First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *Repository) CreateSession(ctx context.Context, item *model.BidAskSession) error {
	now := time.Now().Unix()
	if item.CreateTime == 0 {
		item.CreateTime = now
	}
	if item.UpdateTime == 0 {
		item.UpdateTime = now
	}
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *Repository) TouchSession(ctx context.Context, userID int64, sessionID, title string) error {
	updates := map[string]any{
		"update_time": time.Now().Unix(),
	}
	if strings.TrimSpace(title) != "" {
		updates["title"] = strings.TrimSpace(title)
	}
	return r.db.WithContext(ctx).
		Model(&model.BidAskSession{}).
		Where("session_id = ? AND user_id = ?", strings.TrimSpace(sessionID), userID).
		Updates(updates).Error
}

func (r *Repository) DeleteSession(ctx context.Context, userID int64, sessionID string) (int64, error) {
	res := r.db.WithContext(ctx).
		Where("session_id = ? AND user_id = ?", strings.TrimSpace(sessionID), userID).
		Delete(&model.BidAskSession{})
	return res.RowsAffected, res.Error
}
