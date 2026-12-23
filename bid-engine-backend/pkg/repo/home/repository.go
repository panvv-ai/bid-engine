package home

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"bid-engine/lib/common/storage"
	llmrepo "bid-engine/pkg/repo/llm"
)

const (
	ModuleBidAsk        = "bid_ask"
	ModuleBidAnalysis   = "bid_analysis"
	ModuleBidGeneration = "bid_generation"
	ModuleBidReview     = "bid_review"
	ModuleMaterial      = "material"
)

type ModuleStat struct {
	Count          int64            `json:"count"`
	AttentionCount int64            `json:"attention_count"`
	RunningCount   int64            `json:"running_count"`
	Breakdown      map[string]int64 `json:"breakdown,omitempty"`
}

type StatsSummary struct {
	RunningTotal        int64 `json:"running_total"`
	ActionRequiredTotal int64 `json:"action_required_total"`
	PeriodTotal         int64 `json:"period_total"`
}

type WorkItem struct {
	Module        string    `json:"module"`
	ID            int64     `json:"id"`
	SessionID     string    `json:"session_id,omitempty"`
	ScopeType     string    `json:"scope_type,omitempty"`
	Name          string    `json:"name"`
	Status        string    `json:"status"`
	Stage         string    `json:"stage"`
	Progress      int32     `json:"progress"`
	UpdatedAt     time.Time `json:"updated_at"`
	WarningCount  int32     `json:"warning_count"`
	ErrorCount    int32     `json:"error_count"`
	TodoCount     int32     `json:"todo_count"`
	IsActive      bool      `json:"is_active"`
	AttentionType string    `json:"attention_type,omitempty"`
	Priority      int       `json:"-"`
}

type WorkCounts struct {
	All       int64 `json:"all"`
	Active    int64 `json:"active"`
	Completed int64 `json:"completed"`
}

type RecentWorkResult struct {
	Items  []WorkItem `json:"items"`
	Counts WorkCounts `json:"counts"`
}

type TrendPoint struct {
	Date          string `json:"date"`
	BidAsk        int64  `json:"bid_ask"`
	BidAnalysis   int64  `json:"bid_analysis"`
	BidGeneration int64  `json:"bid_generation"`
	BidReview     int64  `json:"bid_review"`
	Total         int64  `json:"total"`
}

type FunnelCounts struct {
	IntelFavorites int64 `json:"intel_favorites"`
	BidAnalysis    int64 `json:"bid_analysis"`
	BidGeneration  int64 `json:"bid_generation"`
	BidReview      int64 `json:"bid_review"`
	Exports        int64 `json:"exports"`
}

type TelemetryData struct {
	Period        string       `json:"period"`
	TrendDays     int          `json:"trend_days"`
	Trend         []TrendPoint `json:"trend"`
	FunnelPeriod  FunnelCounts `json:"funnel_period"`
	FunnelAllTime FunnelCounts `json:"funnel_all_time"`
}

type LLMConfigStatus struct {
	Modules        map[string]bool `json:"modules"`
	MissingModules []string        `json:"missing_modules"`
}

type Repository struct {
	db *gorm.DB
}

func New() *Repository {
	return &Repository{db: storage.GetDB()}
}

func NewWithDB(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Stats(ctx context.Context, userID int64, start, end time.Time) (map[string]ModuleStat, StatsSummary, error) {
	type countRow struct {
		Count          int64
		RunningCount   int64
		AttentionCount int64
		ActionRequired int64
	}

	queries := []struct {
		key            string
		table          string
		baseWhere      string
		running        string
		attention      string
		actionRequired string
	}{
		{
			key:            ModuleBidAnalysis,
			table:          "bid_analysis_v3_project",
			baseWhere:      "user_id = ? AND is_internal = 0",
			running:        "status = 'running'",
			attention:      "status IN ('running','paused','failed','succeeded_with_warnings')",
			actionRequired: "status IN ('paused','failed','succeeded_with_warnings')",
		},
		{
			key:            ModuleBidGeneration,
			table:          "bid_gen_project",
			baseWhere:      "user_id = ? AND deleted_at IS NULL",
			running:        "status IN ('parsing','generating')",
			attention:      "status IN ('parsing','generating','outline_review','failed')",
			actionRequired: "status IN ('outline_review','failed')",
		},
		{
			key:            ModuleBidReview,
			table:          "bid_review_v2_project",
			baseWhere:      "user_id = ?",
			running:        "status = 'running'",
			attention:      "status IN ('running','failed') OR (status = 'succeed' AND (warning_items > 0 OR error_items > 0 OR todo_items > 0))",
			actionRequired: "status = 'failed' OR (status = 'succeed' AND (warning_items > 0 OR error_items > 0 OR todo_items > 0))",
		},
	}

	modules := make(map[string]ModuleStat, 5)
	var summary StatsSummary

	for _, query := range queries {
		var row countRow
		selectSQL := fmt.Sprintf(
			"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at <= ? THEN 1 ELSE 0 END), 0) AS count, "+
				"COALESCE(SUM(CASE WHEN %s THEN 1 ELSE 0 END), 0) AS running_count, "+
				"COALESCE(SUM(CASE WHEN %s THEN 1 ELSE 0 END), 0) AS attention_count, "+
				"COALESCE(SUM(CASE WHEN %s THEN 1 ELSE 0 END), 0) AS action_required",
			query.running, query.attention, query.actionRequired,
		)
		if err := r.db.WithContext(ctx).Table(query.table).
			Select(selectSQL, start, end).
			Where(query.baseWhere, userID).
			Scan(&row).Error; err != nil {
			return nil, StatsSummary{}, fmt.Errorf("count %s: %w", query.key, err)
		}
		modules[query.key] = ModuleStat{
			Count:          row.Count,
			AttentionCount: row.AttentionCount,
			RunningCount:   row.RunningCount,
		}
		summary.RunningTotal += row.RunningCount
		summary.ActionRequiredTotal += row.ActionRequired
		summary.PeriodTotal += row.Count
	}

	// 评标 / 问标周期会话数（bid_ask_session 使用秒级时间戳 create_time）
	var askCount int64
	if err := r.db.WithContext(ctx).Table("bid_ask_session").
		Where("user_id = ? AND create_time >= ? AND create_time <= ?", userID, start.Unix(), end.Unix()).
		Count(&askCount).Error; err != nil {
		return nil, StatsSummary{}, fmt.Errorf("count %s: %w", ModuleBidAsk, err)
	}
	modules[ModuleBidAsk] = ModuleStat{Count: askCount}
	summary.PeriodTotal += askCount

	breakdown := map[string]int64{
		"qualification": 0,
		"performance":   0,
		"personnel":     0,
		"product":       0,
		"template":      0,
	}
	var assetRows []struct {
		AssetType string `gorm:"column:asset_type"`
		Cnt       int64  `gorm:"column:cnt"`
	}
	if err := r.db.WithContext(ctx).
		Table("material_asset").
		Select("asset_type, COUNT(*) AS cnt").
		Where("user_id = ? AND status = 1", userID).
		Group("asset_type").
		Scan(&assetRows).Error; err != nil {
		return nil, StatsSummary{}, fmt.Errorf("count material_asset: %w", err)
	}
	var materialTotal int64
	for _, row := range assetRows {
		if row.AssetType != "" {
			breakdown[row.AssetType] = row.Cnt
		}
		materialTotal += row.Cnt
	}
	modules[ModuleMaterial] = ModuleStat{Count: materialTotal, Breakdown: breakdown}

	return modules, summary, nil
}

// RecentWork 返回合并后的近期工作清单（进行中/失败/待确认置顶，其余按更新时间倒序），同时返回状态计数。
func (r *Repository) RecentWork(ctx context.Context, userID int64, limit int, statusFilter, moduleFilter string) (RecentWorkResult, error) {
	statusFilter = normalizeStatusFilter(statusFilter)
	moduleFilter = normalizeModuleFilter(moduleFilter)

	include := func(mod string) bool {
		return moduleFilter == "all" || moduleFilter == mod
	}

	var counts WorkCounts
	items := make([]WorkItem, 0, limit*2)

	// 1. 招标解析 V3
	if include(ModuleBidAnalysis) {
		activeCond := "status IN ('running','paused','failed')"
		completedCond := "status NOT IN ('running','paused','failed')"

		c, err := r.countSplit(ctx, "bid_analysis_v3_project", "user_id = ? AND is_internal = 0", activeCond, userID)
		if err != nil {
			return RecentWorkResult{}, fmt.Errorf("count recent bid_analysis: %w", err)
		}
		counts.All += c.All
		counts.Active += c.Active
		counts.Completed += c.Completed

		fetched, err := r.fetchAnalysisWork(ctx, userID, limit, statusFilter, activeCond, completedCond)
		if err != nil {
			return RecentWorkResult{}, err
		}
		items = append(items, fetched...)
	}

	// 2. 标书生成
	if include(ModuleBidGeneration) {
		activeCond := "status IN ('parsing','generating','outline_review','failed')"
		completedCond := "status NOT IN ('parsing','generating','outline_review','failed')"

		c, err := r.countSplit(ctx, "bid_gen_project", "user_id = ? AND deleted_at IS NULL", activeCond, userID)
		if err != nil {
			return RecentWorkResult{}, fmt.Errorf("count recent bid_generation: %w", err)
		}
		counts.All += c.All
		counts.Active += c.Active
		counts.Completed += c.Completed

		fetched, err := r.fetchGenerationWork(ctx, userID, limit, statusFilter, activeCond, completedCond)
		if err != nil {
			return RecentWorkResult{}, err
		}
		items = append(items, fetched...)
	}

	// 3. 标书审核 V2（修复原查询旧表 bid_review_project 导致已删记录残留的问题）
	if include(ModuleBidReview) {
		activeCond := "status IN ('running','failed')"
		completedCond := "status NOT IN ('running','failed')"

		c, err := r.countSplit(ctx, "bid_review_v2_project", "user_id = ?", activeCond, userID)
		if err != nil {
			return RecentWorkResult{}, fmt.Errorf("count recent bid_review: %w", err)
		}
		counts.All += c.All
		counts.Active += c.Active
		counts.Completed += c.Completed

		fetched, err := r.fetchReviewWork(ctx, userID, limit, statusFilter, activeCond, completedCond)
		if err != nil {
			return RecentWorkResult{}, err
		}
		items = append(items, fetched...)
	}

	// 4. 评标 / 问标会话
	if include(ModuleBidAsk) {
		var askTotal int64
		if err := r.db.WithContext(ctx).Table("bid_ask_session").
			Where("user_id = ?", userID).
			Count(&askTotal).Error; err != nil {
			return RecentWorkResult{}, fmt.Errorf("count recent bid_ask: %w", err)
		}
		counts.All += askTotal
		counts.Completed += askTotal

		if statusFilter != "active" {
			fetched, err := r.fetchAskWork(ctx, userID, limit)
			if err != nil {
				return RecentWorkResult{}, err
			}
			items = append(items, fetched...)
		}
	}

	sortWorkItems(items)
	if len(items) > limit {
		items = items[:limit]
	}

	return RecentWorkResult{
		Items:  items,
		Counts: counts,
	}, nil
}

// Attention 兼容保留的待关注接口（已切换至 bid_review_v2_project）。
func (r *Repository) Attention(ctx context.Context, userID int64, limit int) ([]WorkItem, error) {
	query := `
		SELECT * FROM (
			SELECT 'bid_analysis' AS module, id, name, status, stage, progress, updated_at,
				warning_count, 0 AS error_count, 0 AS todo_count,
				CASE
					WHEN status = 'failed' THEN 'failed'
					WHEN status = 'succeeded_with_warnings' THEN 'risk'
					WHEN status = 'paused' THEN 'action_required'
					ELSE 'running'
				END AS attention_type,
				CASE WHEN status = 'failed' THEN 4 WHEN status = 'succeeded_with_warnings' THEN 3 WHEN status = 'paused' THEN 2 ELSE 1 END AS priority
			FROM bid_analysis_v3_project
			WHERE user_id = ? AND is_internal = 0 AND status IN ('running','paused','failed','succeeded_with_warnings')
			UNION ALL
			SELECT 'bid_generation' AS module, id, name, status, stage, progress, updated_at,
				0 AS warning_count, 0 AS error_count, 0 AS todo_count,
				CASE WHEN status = 'failed' THEN 'failed' WHEN status = 'outline_review' THEN 'action_required' ELSE 'running' END AS attention_type,
				CASE WHEN status = 'failed' THEN 4 WHEN status = 'outline_review' THEN 2 ELSE 1 END AS priority
			FROM bid_gen_project
			WHERE user_id = ? AND deleted_at IS NULL AND status IN ('parsing','generating','outline_review','failed')
			UNION ALL
			SELECT 'bid_review' AS module, id, name, status, stage, progress, updated_at,
				warning_items AS warning_count, error_items AS error_count, todo_items AS todo_count,
				CASE WHEN status = 'failed' THEN 'failed' WHEN error_items > 0 OR todo_items > 0 OR warning_items > 0 THEN 'risk' ELSE 'running' END AS attention_type,
				CASE WHEN status = 'failed' THEN 4 WHEN error_items > 0 OR todo_items > 0 OR warning_items > 0 THEN 3 ELSE 1 END AS priority
			FROM bid_review_v2_project
			WHERE user_id = ? AND (status IN ('running','failed') OR (status = 'succeed' AND (warning_items > 0 OR error_items > 0 OR todo_items > 0)))
		) AS attention_work
		ORDER BY priority DESC, updated_at DESC, id DESC
		LIMIT ?`

	items := make([]WorkItem, 0, limit)
	if err := r.db.WithContext(ctx).Raw(query, userID, userID, userID, limit).Scan(&items).Error; err != nil {
		return nil, fmt.Errorf("list attention work: %w", err)
	}
	return items, nil
}

// Telemetry 聚合当前用户的近期活跃趋势（按本地自然日）与投标推进漏斗（周期 + 历史累计）。
func (r *Repository) Telemetry(ctx context.Context, userID int64, period string, start, end time.Time, trendDays int) (TelemetryData, error) {
	if trendDays != 30 {
		trendDays = 7
	}
	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	trendStart := todayStart.AddDate(0, 0, -(trendDays - 1))

	trend := make([]TrendPoint, trendDays)
	dateIdx := make(map[string]int, trendDays)
	for i := 0; i < trendDays; i++ {
		day := trendStart.AddDate(0, 0, i).Format("2006-01-02")
		trend[i] = TrendPoint{Date: day}
		dateIdx[day] = i
	}

	if err := r.fillTimeTrend(ctx, "bid_analysis_v3_project", "user_id = ? AND is_internal = 0 AND updated_at >= ?", userID, trendStart, dateIdx, func(idx int) {
		trend[idx].BidAnalysis++
		trend[idx].Total++
	}); err != nil {
		return TelemetryData{}, fmt.Errorf("trend bid_analysis: %w", err)
	}
	if err := r.fillTimeTrend(ctx, "bid_gen_project", "user_id = ? AND deleted_at IS NULL AND updated_at >= ?", userID, trendStart, dateIdx, func(idx int) {
		trend[idx].BidGeneration++
		trend[idx].Total++
	}); err != nil {
		return TelemetryData{}, fmt.Errorf("trend bid_generation: %w", err)
	}
	if err := r.fillTimeTrend(ctx, "bid_review_v2_project", "user_id = ? AND updated_at >= ?", userID, trendStart, dateIdx, func(idx int) {
		trend[idx].BidReview++
		trend[idx].Total++
	}); err != nil {
		return TelemetryData{}, fmt.Errorf("trend bid_review: %w", err)
	}
	if err := r.fillUnixTrend(ctx, "bid_ask_session", "user_id = ? AND update_time >= ?", userID, trendStart.Unix(), now.Location(), dateIdx, func(idx int) {
		trend[idx].BidAsk++
		trend[idx].Total++
	}); err != nil {
		return TelemetryData{}, fmt.Errorf("trend bid_ask: %w", err)
	}

	var funnelPeriod, funnelAll FunnelCounts

	favP, favA, err := r.countPeriodAndAll(ctx, "tender_intel_favorite", "user_id = ?", userID, start, end)
	if err != nil {
		return TelemetryData{}, fmt.Errorf("funnel intel_favorites: %w", err)
	}
	funnelPeriod.IntelFavorites, funnelAll.IntelFavorites = favP, favA

	anaP, anaA, err := r.countPeriodAndAll(ctx, "bid_analysis_v3_project", "user_id = ? AND is_internal = 0", userID, start, end)
	if err != nil {
		return TelemetryData{}, fmt.Errorf("funnel bid_analysis: %w", err)
	}
	funnelPeriod.BidAnalysis, funnelAll.BidAnalysis = anaP, anaA

	genP, genA, err := r.countPeriodAndAll(ctx, "bid_gen_project", "user_id = ? AND deleted_at IS NULL", userID, start, end)
	if err != nil {
		return TelemetryData{}, fmt.Errorf("funnel bid_generation: %w", err)
	}
	funnelPeriod.BidGeneration, funnelAll.BidGeneration = genP, genA

	revP, revA, err := r.countPeriodAndAll(ctx, "bid_review_v2_project", "user_id = ?", userID, start, end)
	if err != nil {
		return TelemetryData{}, fmt.Errorf("funnel bid_review: %w", err)
	}
	funnelPeriod.BidReview, funnelAll.BidReview = revP, revA

	genExpP, genExpA, err := r.countPeriodAndAll(ctx, "bid_gen_export_record", "user_id = ? AND status = 'succeeded'", userID, start, end)
	if err != nil {
		return TelemetryData{}, fmt.Errorf("funnel bid_gen_export: %w", err)
	}
	revExpP, revExpA, err := r.countPeriodAndAll(ctx, "bid_review_v2_export_record", "user_id = ?", userID, start, end)
	if err != nil {
		return TelemetryData{}, fmt.Errorf("funnel bid_review_export: %w", err)
	}
	funnelPeriod.Exports = genExpP + revExpP
	funnelAll.Exports = genExpA + revExpA

	return TelemetryData{
		Period:        period,
		TrendDays:     trendDays,
		Trend:         trend,
		FunnelPeriod:  funnelPeriod,
		FunnelAllTime: funnelAll,
	}, nil
}

func (r *Repository) LLMConfigStatus(ctx context.Context, userID int64) (LLMConfigStatus, error) {
	var configured []string
	if err := r.db.WithContext(ctx).Table("user_llm_config").
		Where("user_id = ? AND TRIM(api_key) <> ''", userID).
		Pluck("module", &configured).Error; err != nil {
		return LLMConfigStatus{}, fmt.Errorf("list llm config: %w", err)
	}

	configuredSet := make(map[string]bool, len(configured))
	for _, module := range configured {
		configuredSet[strings.TrimSpace(module)] = true
	}
	allConfigured := configuredSet[llmrepo.ModuleAll]
	modules := make(map[string]bool, len(llmrepo.BusinessModules))
	missing := make([]string, 0, len(llmrepo.BusinessModules))
	for _, module := range llmrepo.BusinessModules {
		ready := allConfigured || configuredSet[module]
		modules[module] = ready
		if !ready {
			missing = append(missing, module)
		}
	}
	return LLMConfigStatus{Modules: modules, MissingModules: missing}, nil
}

// ===== 内部辅助方法 =====

func normalizeStatusFilter(v string) string {
	switch strings.TrimSpace(strings.ToLower(v)) {
	case "active", "completed":
		return strings.TrimSpace(strings.ToLower(v))
	default:
		return "all"
	}
}

func normalizeModuleFilter(v string) string {
	switch strings.TrimSpace(strings.ToLower(v)) {
	case ModuleBidAsk, ModuleBidAnalysis, ModuleBidGeneration, ModuleBidReview:
		return strings.TrimSpace(strings.ToLower(v))
	default:
		return "all"
	}
}

func (r *Repository) countSplit(ctx context.Context, table, baseWhere, activeCond string, userID int64) (WorkCounts, error) {
	type splitRow struct {
		TotalCount int64
		Active     int64
	}
	var row splitRow
	selectSQL := fmt.Sprintf("COUNT(*) AS total_count, COALESCE(SUM(CASE WHEN %s THEN 1 ELSE 0 END), 0) AS active", activeCond)
	if err := r.db.WithContext(ctx).Table(table).
		Select(selectSQL).
		Where(baseWhere, userID).
		Scan(&row).Error; err != nil {
		return WorkCounts{}, err
	}
	completed := row.TotalCount - row.Active
	if completed < 0 {
		completed = 0
	}
	return WorkCounts{All: row.TotalCount, Active: row.Active, Completed: completed}, nil
}

func (r *Repository) fetchAnalysisWork(ctx context.Context, userID int64, limit int, statusFilter, activeCond, completedCond string) ([]WorkItem, error) {
	type analysisRow struct {
		ID           int64
		Name         string
		Status       string
		Stage        string
		Progress     int32
		WarningCount int32
		UpdatedAt    time.Time
	}
	load := func(extraWhere string) ([]analysisRow, error) {
		var rows []analysisRow
		err := r.db.WithContext(ctx).Table("bid_analysis_v3_project").
			Select("id, name, status, stage, progress, warning_count, updated_at").
			Where("user_id = ? AND is_internal = 0 AND "+extraWhere, userID).
			Order("updated_at DESC, id DESC").
			Limit(limit).
			Scan(&rows).Error
		return rows, err
	}

	var rows []analysisRow
	if statusFilter != "completed" {
		part, err := load(activeCond)
		if err != nil {
			return nil, fmt.Errorf("list active bid_analysis: %w", err)
		}
		rows = append(rows, part...)
	}
	if statusFilter != "active" {
		part, err := load(completedCond)
		if err != nil {
			return nil, fmt.Errorf("list completed bid_analysis: %w", err)
		}
		rows = append(rows, part...)
	}

	out := make([]WorkItem, 0, len(rows))
	for _, row := range rows {
		item := WorkItem{
			Module:       ModuleBidAnalysis,
			ID:           row.ID,
			Name:         row.Name,
			Status:       row.Status,
			Stage:        row.Stage,
			Progress:     row.Progress,
			UpdatedAt:    row.UpdatedAt,
			WarningCount: row.WarningCount,
		}
		switch row.Status {
		case "failed":
			item.IsActive = true
			item.AttentionType = "failed"
			item.Priority = 4
		case "paused":
			item.IsActive = true
			item.AttentionType = "action_required"
			item.Priority = 3
		case "running":
			item.IsActive = true
			item.AttentionType = "running"
			item.Priority = 2
		case "succeeded_with_warnings":
			item.AttentionType = "risk"
		}
		out = append(out, item)
	}
	return out, nil
}

func (r *Repository) fetchGenerationWork(ctx context.Context, userID int64, limit int, statusFilter, activeCond, completedCond string) ([]WorkItem, error) {
	type genRow struct {
		ID        int64
		Name      string
		Status    string
		Stage     string
		Progress  int32
		UpdatedAt time.Time
	}
	load := func(extraWhere string) ([]genRow, error) {
		var rows []genRow
		err := r.db.WithContext(ctx).Table("bid_gen_project").
			Select("id, name, status, stage, progress, updated_at").
			Where("user_id = ? AND deleted_at IS NULL AND "+extraWhere, userID).
			Order("updated_at DESC, id DESC").
			Limit(limit).
			Scan(&rows).Error
		return rows, err
	}

	var rows []genRow
	if statusFilter != "completed" {
		part, err := load(activeCond)
		if err != nil {
			return nil, fmt.Errorf("list active bid_generation: %w", err)
		}
		rows = append(rows, part...)
	}
	if statusFilter != "active" {
		part, err := load(completedCond)
		if err != nil {
			return nil, fmt.Errorf("list completed bid_generation: %w", err)
		}
		rows = append(rows, part...)
	}

	out := make([]WorkItem, 0, len(rows))
	for _, row := range rows {
		item := WorkItem{
			Module:    ModuleBidGeneration,
			ID:        row.ID,
			Name:      row.Name,
			Status:    row.Status,
			Stage:     row.Stage,
			Progress:  row.Progress,
			UpdatedAt: row.UpdatedAt,
		}
		switch row.Status {
		case "failed":
			item.IsActive = true
			item.AttentionType = "failed"
			item.Priority = 4
		case "outline_review":
			item.IsActive = true
			item.AttentionType = "action_required"
			item.Priority = 3
		case "parsing", "generating":
			item.IsActive = true
			item.AttentionType = "running"
			item.Priority = 2
		}
		out = append(out, item)
	}
	return out, nil
}

func (r *Repository) fetchReviewWork(ctx context.Context, userID int64, limit int, statusFilter, activeCond, completedCond string) ([]WorkItem, error) {
	type reviewRow struct {
		ID           int64
		Name         string
		Status       string
		Stage        string
		Progress     int32
		WarningItems int32
		ErrorItems   int32
		TodoItems    int32
		UpdatedAt    time.Time
	}
	load := func(extraWhere string) ([]reviewRow, error) {
		var rows []reviewRow
		err := r.db.WithContext(ctx).Table("bid_review_v2_project").
			Select("id, name, status, stage, progress, warning_items, error_items, todo_items, updated_at").
			Where("user_id = ? AND "+extraWhere, userID).
			Order("updated_at DESC, id DESC").
			Limit(limit).
			Scan(&rows).Error
		return rows, err
	}

	var rows []reviewRow
	if statusFilter != "completed" {
		part, err := load(activeCond)
		if err != nil {
			return nil, fmt.Errorf("list active bid_review: %w", err)
		}
		rows = append(rows, part...)
	}
	if statusFilter != "active" {
		part, err := load(completedCond)
		if err != nil {
			return nil, fmt.Errorf("list completed bid_review: %w", err)
		}
		rows = append(rows, part...)
	}

	out := make([]WorkItem, 0, len(rows))
	for _, row := range rows {
		item := WorkItem{
			Module:       ModuleBidReview,
			ID:           row.ID,
			Name:         row.Name,
			Status:       row.Status,
			Stage:        row.Stage,
			Progress:     row.Progress,
			UpdatedAt:    row.UpdatedAt,
			WarningCount: row.WarningItems,
			ErrorCount:   row.ErrorItems,
			TodoCount:    row.TodoItems,
		}
		switch row.Status {
		case "failed":
			item.IsActive = true
			item.AttentionType = "failed"
			item.Priority = 4
		case "running":
			item.IsActive = true
			item.AttentionType = "running"
			item.Priority = 2
		case "succeed":
			if row.ErrorItems > 0 || row.TodoItems > 0 || row.WarningItems > 0 {
				item.AttentionType = "risk"
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func (r *Repository) fetchAskWork(ctx context.Context, userID int64, limit int) ([]WorkItem, error) {
	type askRow struct {
		ID         int64
		SessionID  string
		ScopeType  string
		Title      string
		UpdateTime int64
	}
	var rows []askRow
	if err := r.db.WithContext(ctx).Table("bid_ask_session").
		Select("id, session_id, scope_type, title, update_time").
		Where("user_id = ?", userID).
		Order("update_time DESC, id DESC").
		Limit(limit).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list recent bid_ask: %w", err)
	}
	out := make([]WorkItem, 0, len(rows))
	for _, row := range rows {
		title := strings.TrimSpace(row.Title)
		if title == "" {
			title = "未命名评标对话"
		}
		out = append(out, WorkItem{
			Module:    ModuleBidAsk,
			ID:        row.ID,
			SessionID: row.SessionID,
			ScopeType: row.ScopeType,
			Name:      title,
			Status:    "session",
			Stage:     row.ScopeType,
			UpdatedAt: time.Unix(row.UpdateTime, 0),
		})
	}
	return out, nil
}

func sortWorkItems(items []WorkItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].IsActive != items[j].IsActive {
			return items[i].IsActive
		}
		if items[i].Priority != items[j].Priority {
			return items[i].Priority > items[j].Priority
		}
		if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].UpdatedAt.After(items[j].UpdatedAt)
		}
		return items[i].ID > items[j].ID
	})
}

func (r *Repository) fillTimeTrend(ctx context.Context, table, where string, userID int64, since time.Time, dateIdx map[string]int, onHit func(int)) error {
	var timestamps []time.Time
	if err := r.db.WithContext(ctx).Table(table).
		Where(where, userID, since).
		Pluck("updated_at", &timestamps).Error; err != nil {
		return err
	}
	for _, ts := range timestamps {
		if idx, ok := dateIdx[ts.In(time.Local).Format("2006-01-02")]; ok {
			onHit(idx)
		}
	}
	return nil
}

func (r *Repository) fillUnixTrend(ctx context.Context, table, where string, userID int64, sinceUnix int64, loc *time.Location, dateIdx map[string]int, onHit func(int)) error {
	var timestamps []int64
	if err := r.db.WithContext(ctx).Table(table).
		Where(where, userID, sinceUnix).
		Pluck("update_time", &timestamps).Error; err != nil {
		return err
	}
	for _, sec := range timestamps {
		if sec <= 0 {
			continue
		}
		if idx, ok := dateIdx[time.Unix(sec, 0).In(loc).Format("2006-01-02")]; ok {
			onHit(idx)
		}
	}
	return nil
}

func (r *Repository) countPeriodAndAll(ctx context.Context, table, baseWhere string, userID int64, start, end time.Time) (int64, int64, error) {
	type pairRow struct {
		PeriodCount int64
		AllCount    int64
	}
	var row pairRow
	if err := r.db.WithContext(ctx).Table(table).
		Select("COALESCE(SUM(CASE WHEN created_at >= ? AND created_at <= ? THEN 1 ELSE 0 END), 0) AS period_count, COUNT(*) AS all_count", start, end).
		Where(baseWhere, userID).
		Scan(&row).Error; err != nil {
		return 0, 0, err
	}
	return row.PeriodCount, row.AllCount, nil
}
