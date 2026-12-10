package home

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupHomeTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	ddls := []string{
		`CREATE TABLE bid_analysis_v3_project (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			status TEXT NOT NULL,
			stage TEXT NOT NULL DEFAULT '',
			progress INTEGER NOT NULL DEFAULT 0,
			warning_count INTEGER NOT NULL DEFAULT 0,
			user_id INTEGER NOT NULL,
			is_internal INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		)`,
		`CREATE TABLE bid_gen_project (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			status TEXT NOT NULL,
			stage TEXT NOT NULL DEFAULT '',
			progress INTEGER NOT NULL DEFAULT 0,
			user_id INTEGER NOT NULL,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL,
			deleted_at DATETIME
		)`,
		`CREATE TABLE bid_review_v2_project (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			status TEXT NOT NULL,
			stage TEXT NOT NULL DEFAULT '',
			progress INTEGER NOT NULL DEFAULT 0,
			warning_items INTEGER NOT NULL DEFAULT 0,
			error_items INTEGER NOT NULL DEFAULT 0,
			todo_items INTEGER NOT NULL DEFAULT 0,
			user_id INTEGER NOT NULL,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		)`,
		`CREATE TABLE bid_review_project (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			status TEXT NOT NULL,
			stage TEXT NOT NULL DEFAULT '',
			progress INTEGER NOT NULL DEFAULT 0,
			warning_items INTEGER NOT NULL DEFAULT 0,
			error_items INTEGER NOT NULL DEFAULT 0,
			user_id INTEGER NOT NULL,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		)`,
		`CREATE TABLE bid_ask_session (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			user_id INTEGER NOT NULL,
			scope_type TEXT NOT NULL DEFAULT 'global',
			title TEXT NOT NULL DEFAULT '',
			create_time INTEGER NOT NULL,
			update_time INTEGER NOT NULL
		)`,
		`CREATE TABLE material_qualification (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL)`,
		`CREATE TABLE material_performance (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL)`,
		`CREATE TABLE material_template (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL)`,
		`CREATE TABLE tender_intel_favorite (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, notice_id INTEGER NOT NULL, created_at DATETIME NOT NULL)`,
		`CREATE TABLE bid_gen_export_record (id INTEGER PRIMARY KEY AUTOINCREMENT, project_id INTEGER NOT NULL, status TEXT NOT NULL, user_id INTEGER NOT NULL, created_at DATETIME NOT NULL)`,
		`CREATE TABLE bid_review_v2_export_record (id INTEGER PRIMARY KEY AUTOINCREMENT, project_id INTEGER NOT NULL, user_id INTEGER NOT NULL, created_at DATETIME NOT NULL)`,
	}
	for _, ddl := range ddls {
		require.NoError(t, db.Exec(ddl).Error)
	}
	return db
}

func TestHomeStatsAndRecentWorkUsesReviewV2AndPriorityOrder(t *testing.T) {
	db := setupHomeTestDB(t)
	repo := NewWithDB(db)
	ctx := context.Background()

	now := time.Now()
	hourAgo := now.Add(-1 * time.Hour)
	twoHoursAgo := now.Add(-2 * time.Hour)
	yesterday := now.Add(-26 * time.Hour)

	// 旧 V1 审核表残留记录：绝不能出现在首页统计或近期工作中
	require.NoError(t, db.Exec(
		`INSERT INTO bid_review_project (name, status, user_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		"已删除的旧V1审核项目", "failed", 10, now, now,
	).Error)

	// 招标解析 V3：1 条运行中，1 条内部项目（应忽略），1 条已完成
	require.NoError(t, db.Exec(
		`INSERT INTO bid_analysis_v3_project (name, status, stage, progress, warning_count, user_id, is_internal, created_at, updated_at) VALUES
		('解析-运行中', 'running', 'chapter_fact_extracting', 65, 0, 10, 0, ?, ?),
		('解析-内部隐藏', 'running', 'document_preprocessing', 10, 0, 10, 1, ?, ?),
		('解析-已完成最新', 'succeeded', 'completed', 100, 0, 10, 0, ?, ?)`,
		twoHoursAgo, twoHoursAgo, now, now, now, now,
	).Error)

	// 标书生成：1 条待确认大纲，1 条软删除（应忽略）
	require.NoError(t, db.Exec(
		`INSERT INTO bid_gen_project (name, status, stage, progress, user_id, created_at, updated_at, deleted_at) VALUES
		('写标-待确认大纲', 'outline_review', 'outline', 40, 10, ?, ?, NULL),
		('写标-已删除', 'failed', 'failed', 0, 10, ?, ?, ?)`,
		hourAgo, hourAgo, now, now, now,
	).Error)

	// 标书审核 V2：1 条失败，1 条已完成带风险
	require.NoError(t, db.Exec(
		`INSERT INTO bid_review_v2_project (name, status, stage, progress, warning_items, error_items, todo_items, user_id, created_at, updated_at) VALUES
		('审标V2-失败', 'failed', 'reviewing', 50, 0, 2, 1, 10, ?, ?),
		('审标V2-有风险', 'succeed', 'done', 100, 3, 1, 2, 10, ?, ?)`,
		yesterday, yesterday, hourAgo, hourAgo,
	).Error)

	// 评标 / 问标会话
	require.NoError(t, db.Exec(
		`INSERT INTO bid_ask_session (session_id, user_id, scope_type, title, create_time, update_time) VALUES
		('sess-1', 10, 'intel', '某智慧水务可行性评估', ?, ?)`,
		now.Unix()-600, now.Unix()-300,
	).Error)

	// 素材库
	require.NoError(t, db.Exec(`INSERT INTO material_qualification (user_id) VALUES (10), (10)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO material_performance (user_id) VALUES (10)`).Error)

	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).AddDate(0, -1, 0)
	modules, summary, err := repo.Stats(ctx, 10, start, now.Add(time.Minute))
	require.NoError(t, err)

	require.Equal(t, int64(2), modules[ModuleBidAnalysis].Count)
	require.Equal(t, int64(1), modules[ModuleBidAnalysis].RunningCount)
	require.Equal(t, int64(1), modules[ModuleBidGeneration].Count)
	require.Equal(t, int64(2), modules[ModuleBidReview].Count)
	require.Equal(t, int64(1), modules[ModuleBidAsk].Count)
	require.Equal(t, int64(3), modules[ModuleMaterial].Count)
	require.Equal(t, int64(1), summary.RunningTotal)
	require.Equal(t, int64(3), summary.ActionRequiredTotal) // outline_review + review failed + review succeed with risk
	require.Equal(t, int64(6), summary.PeriodTotal)

	// 验证近期工作合并排序：置顶区(failed > outline_review > running) 排在 最新已完成之前，且无 V1 残留
	recent, err := repo.RecentWork(ctx, 10, 15, "all", "all")
	require.NoError(t, err)
	require.Equal(t, int64(6), recent.Counts.All)
	require.Equal(t, int64(3), recent.Counts.Active)
	require.Equal(t, int64(3), recent.Counts.Completed)

	names := make([]string, 0, len(recent.Items))
	for _, it := range recent.Items {
		names = append(names, it.Name)
		require.NotContains(t, it.Name, "旧V1")
		require.NotContains(t, it.Name, "已删除")
		require.NotContains(t, it.Name, "内部隐藏")
	}
	require.Equal(t, []string{
		"审标V2-失败",
		"写标-待确认大纲",
		"解析-运行中",
		"解析-已完成最新",
		"某智慧水务可行性评估",
		"审标V2-有风险",
	}, names)
	require.Equal(t, "sess-1", recent.Items[4].SessionID)
	require.Equal(t, "intel", recent.Items[4].ScopeType)
	require.Equal(t, int32(2), recent.Items[5].TodoCount)

	// 验证状态与模块筛选
	onlyActive, err := repo.RecentWork(ctx, 10, 15, "active", "all")
	require.NoError(t, err)
	require.Len(t, onlyActive.Items, 3)

	onlyReview, err := repo.RecentWork(ctx, 10, 15, "all", ModuleBidReview)
	require.NoError(t, err)
	require.Len(t, onlyReview.Items, 2)
	require.Equal(t, int64(1), onlyReview.Counts.Active)
	require.Equal(t, int64(1), onlyReview.Counts.Completed)
}

func TestHomeTelemetryTrendAndFunnel(t *testing.T) {
	db := setupHomeTestDB(t)
	repo := NewWithDB(db)
	ctx := context.Background()

	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, now.Location())
	twoDaysAgo := today.AddDate(0, 0, -2)
	fortyDaysAgo := today.AddDate(0, 0, -40)

	require.NoError(t, db.Exec(`INSERT INTO tender_intel_favorite (user_id, notice_id, created_at) VALUES (7, 101, ?), (7, 102, ?)`, today, fortyDaysAgo).Error)
	require.NoError(t, db.Exec(`INSERT INTO bid_analysis_v3_project (name, status, user_id, is_internal, created_at, updated_at) VALUES ('A1', 'succeeded', 7, 0, ?, ?), ('A2', 'succeeded', 7, 0, ?, ?)`, today, today, fortyDaysAgo, fortyDaysAgo).Error)
	require.NoError(t, db.Exec(`INSERT INTO bid_gen_project (name, status, user_id, created_at, updated_at, deleted_at) VALUES ('G1', 'succeeded', 7, ?, ?, NULL)`, twoDaysAgo, twoDaysAgo).Error)
	require.NoError(t, db.Exec(`INSERT INTO bid_review_v2_project (name, status, user_id, created_at, updated_at) VALUES ('R1', 'succeed', 7, ?, ?)`, today, today).Error)
	require.NoError(t, db.Exec(`INSERT INTO bid_ask_session (session_id, user_id, scope_type, title, create_time, update_time) VALUES ('s1', 7, 'global', 'Q1', ?, ?)`, today.Unix(), today.Unix()).Error)
	require.NoError(t, db.Exec(`INSERT INTO bid_gen_export_record (project_id, status, user_id, created_at) VALUES (1, 'succeeded', 7, ?), (1, 'failed', 7, ?)`, today, today).Error)
	require.NoError(t, db.Exec(`INSERT INTO bid_review_v2_export_record (project_id, user_id, created_at) VALUES (1, 7, ?)`, fortyDaysAgo).Error)

	periodStart := today.AddDate(0, 0, -6)
	data, err := repo.Telemetry(ctx, 7, "week", periodStart, now.Add(time.Minute), 7)
	require.NoError(t, err)

	require.Len(t, data.Trend, 7)
	// 今天应有：bid_analysis(1) + bid_review(1) + bid_ask(1) = 3
	last := data.Trend[len(data.Trend)-1]
	require.Equal(t, today.Format("2006-01-02"), last.Date)
	require.Equal(t, int64(1), last.BidAnalysis)
	require.Equal(t, int64(1), last.BidReview)
	require.Equal(t, int64(1), last.BidAsk)
	require.Equal(t, int64(3), last.Total)

	// 周期漏斗 vs 历史累计漏斗
	require.Equal(t, int64(1), data.FunnelPeriod.IntelFavorites)
	require.Equal(t, int64(2), data.FunnelAllTime.IntelFavorites)
	require.Equal(t, int64(1), data.FunnelPeriod.BidAnalysis)
	require.Equal(t, int64(2), data.FunnelAllTime.BidAnalysis)
	require.Equal(t, int64(1), data.FunnelPeriod.BidGeneration)
	require.Equal(t, int64(1), data.FunnelPeriod.BidReview)
	require.Equal(t, int64(1), data.FunnelPeriod.Exports)  // 仅 succeeded 的生成导出
	require.Equal(t, int64(2), data.FunnelAllTime.Exports) // + 40 天前的审标导出
}
