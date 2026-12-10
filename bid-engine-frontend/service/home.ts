import useAxios from "axios-hooks";

export type HomeModuleKey =
  | "bid_ask"
  | "bid_analysis"
  | "bid_generation"
  | "bid_review"
  | "material"
  | string;

export type HomePeriod = "today" | "week" | "month" | "year";
export type HomeWorkStatusFilter = "all" | "active" | "completed";
export type HomeWorkModuleFilter =
  | "all"
  | "bid_ask"
  | "bid_analysis"
  | "bid_generation"
  | "bid_review";

export interface HomeModuleStat {
  count: number;
  attention_count: number;
  running_count?: number;
  breakdown?: Record<string, number>;
}

export interface HomeStatsSummary {
  running_total: number;
  action_required_total: number;
  period_total: number;
}

/** 招标情报站卡片：全平台今日正常公告 + 当前用户未读提醒 + 启用中订阅数。 */
export interface HomeIntelStat {
  today_new: number;
  unread_alerts: number;
  subscription_count: number;
}

export interface HomeStatsData {
  period: HomePeriod;
  modules: Record<HomeModuleKey, HomeModuleStat>;
  summary?: HomeStatsSummary;
  tender_intel?: HomeIntelStat;
}

export interface HomeWorkItem {
  module: HomeModuleKey;
  id: number;
  session_id?: string;
  scope_type?: string;
  name: string;
  status: string;
  stage: string;
  progress: number;
  updated_at: string;
  warning_count: number;
  error_count: number;
  todo_count?: number;
  is_active?: boolean;
  attention_type?: "failed" | "risk" | "action_required" | "running";
}

export interface HomeWorkCounts {
  all: number;
  active: number;
  completed: number;
}

export interface HomeTrendPoint {
  date: string;
  bid_ask: number;
  bid_analysis: number;
  bid_generation: number;
  bid_review: number;
  total: number;
}

export interface HomeFunnelCounts {
  intel_favorites: number;
  bid_analysis: number;
  bid_generation: number;
  bid_review: number;
  exports: number;
}

export interface HomeTelemetryData {
  period: HomePeriod;
  trend_days: number;
  trend: HomeTrendPoint[];
  funnel_period: HomeFunnelCounts;
  funnel_all_time: HomeFunnelCounts;
}

export interface HomeLLMConfigStatus {
  modules: Record<HomeModuleKey, boolean>;
  missing_modules: HomeModuleKey[];
}

const EMPTY_WORK_ITEMS: HomeWorkItem[] = [];
const EMPTY_COUNTS: HomeWorkCounts = { all: 0, active: 0, completed: 0 };

export const useHomeStats = (period: HomePeriod) => {
  const [{ data, loading, error }, refresh] = useAxios(
    { url: "/home/stats", method: "GET", params: { period } },
    { useCache: false },
  );
  return {
    statsData: data?.data as HomeStatsData | undefined,
    statsLoading: loading,
    statsError: error,
    refreshStats: refresh,
  };
};

export const useHomeRecentWork = (
  status: HomeWorkStatusFilter = "all",
  moduleFilter: HomeWorkModuleFilter = "all",
  limit = 15,
) => {
  const [{ data, loading, error }, refresh] = useAxios(
    {
      url: "/home/recent-work",
      method: "GET",
      params: { status, module: moduleFilter, limit },
    },
    { useCache: false },
  );
  return {
    recentItems: (data?.data?.items || EMPTY_WORK_ITEMS) as HomeWorkItem[],
    recentCounts: (data?.data?.counts || EMPTY_COUNTS) as HomeWorkCounts,
    recentLoading: loading,
    recentError: error,
    refreshRecent: refresh,
  };
};

export const useHomeTelemetry = (period: HomePeriod, trendDays: 7 | 30 = 7) => {
  const [{ data, loading, error }, refresh] = useAxios(
    {
      url: "/home/telemetry",
      method: "GET",
      params: { period, trend_days: trendDays },
    },
    { useCache: false },
  );
  return {
    telemetryData: data?.data as HomeTelemetryData | undefined,
    telemetryLoading: loading,
    telemetryError: error,
    refreshTelemetry: refresh,
  };
};

export const useHomeLLMConfigStatus = () => {
  const [{ data, loading, error }, refresh] = useAxios(
    { url: "/home/llm-config-status", method: "GET" },
    { useCache: false },
  );
  return {
    llmStatus: data?.data as HomeLLMConfigStatus | undefined,
    llmStatusLoading: loading,
    llmStatusError: error,
    refreshLLMStatus: refresh,
  };
};
