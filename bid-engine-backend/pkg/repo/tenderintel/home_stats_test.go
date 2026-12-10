package tenderintel

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCountTodayNewAndEnabledSubscriptions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	require.NoError(t, db.Exec(`CREATE TABLE tender_intel_notice (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		status TEXT NOT NULL DEFAULT 'normal',
		first_seen_at DATETIME NOT NULL
	)`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE tender_intel_subscription (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1
	)`).Error)

	now := time.Now()
	localMidnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	earlyToday := localMidnight.Add(30 * time.Minute) // 本地 00:30（旧 UTC Truncate 在 CST 会漏算）
	yesterdayLate := localMidnight.Add(-1 * time.Minute)

	require.NoError(t, db.Exec(`INSERT INTO tender_intel_notice (status, first_seen_at) VALUES
		('normal', ?),
		('normal', ?),
		('hidden', ?),
		('normal', ?)`,
		earlyToday, now, earlyToday, yesterdayLate,
	).Error)

	require.NoError(t, db.Exec(`INSERT INTO tender_intel_subscription (user_id, enabled) VALUES
		(5, 1),
		(5, 1),
		(5, 0),
		(6, 1)`).Error)

	repo := NewWithDB(db)
	ctx := context.Background()

	todayCount, err := repo.CountTodayNew(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(2), todayCount)

	enabledSubs, err := repo.CountEnabledSubscriptions(ctx, 5)
	require.NoError(t, err)
	require.Equal(t, int64(2), enabledSubs)

	allSubs, err := repo.CountSubscriptions(ctx, 5)
	require.NoError(t, err)
	require.Equal(t, int64(3), allSubs)
}
