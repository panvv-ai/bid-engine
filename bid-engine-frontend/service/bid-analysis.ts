import useAxios from "axios-hooks";

export type AnalysisStatus =
  | "running"
  | "paused"
  | "succeeded"
  | "succeeded_with_warnings"
  | "failed";

export type AnalysisStage =
  | "document_preprocessing"
  | "document_parsing"
  | "document_summary"
  | "chapter_identifying"
  | "chapter_fact_extracting"
  | "content_consolidating";

export interface V3StageRun {
  id: number;
  stage: AnalysisStage;
  status:
    | "pending"
    | "running"
    | "succeeded"
    | "partial"
    | "failed"
    | "skipped";
  total_units: number;
  completed_units: number;
  failed_units: number;
  attempts: number;
  last_error: string;
}

export interface V3RecoveryState {
  available: boolean;
  current_stage: AnalysisStage;
  current_stage_label: string;
  next_stage: AnalysisStage | "pipeline_complete";
  can_retry_current: boolean;
  can_retry_global: boolean;
  can_skip_current: boolean;
  skip_blocked_reason: string;
  last_error: string;
}

export type V3ControlAction = "pause" | "skip";
export type V3ControlMode = "after_stage" | "discard_current";
export type V3ControlStatus =
  | "requested"
  | "applying"
  | "applied"
  | "cancelled"
  | "failed";

export interface V3RunControl {
  id: number;
  project_id: number;
  run_id: number;
  action: V3ControlAction;
  mode: V3ControlMode;
  target_stage: AnalysisStage;
  resume_stage: AnalysisStage | "pipeline_complete";
  status: V3ControlStatus;
  last_error: string;
  requested_at: string;
  applied_at: string | null;
}

export interface V3ListStageRun {
  stage: AnalysisStage | string;
  status:
    | "pending"
    | "running"
    | "succeeded"
    | "partial"
    | "failed"
    | "skipped";
  total_units: number;
  completed_units: number;
  failed_units: number;
}

export interface V3StageProgress {
  completed: number;
  total: number;
  percent: number;
}

export interface V3ProjectListItem {
  id: number;
  run_id: number;
  name: string;
  source_file_name: string;
  status: AnalysisStatus;
  stage: string;
  progress: number;
  page_count: number;
  parsed_pages: number;
  field_count: number;
  clause_count?: number;
  evidence_count: number;
  table_count: number;
  warning_count: number;
  last_error: string;
  fact_subtask?: string;
  fact_subtask_label?: string;
  fact_subtask_progress?: V3StageProgress | null;
  stage_detail?: string;
  stage_progress?: V3StageProgress | null;
  stage_runs?: V3ListStageRun[];
  control: V3RunControl | null;
  can_pause: boolean;
  can_resume: boolean;
  can_skip_current: boolean;
  skip_blocked_reason: string;
  created_at: string;
  updated_at: string;
}

export interface V3StatusCounts {
  all: number;
  running: number;
  paused: number;
  succeeded: number;
  succeeded_with_warnings: number;
  completed: number;
  failed: number;
}

export type BlueprintStatus =
  | "not_generated"
  | "pending"
  | "running"
  | "succeeded"
  | "failed"
  | "invalidated";

export interface V3BlueprintScoringRef {
  score_id: string;
  item: string;
  score: string;
  score_numeric: number;
  criteria_excerpt: string;
}

export interface V3BlueprintRequiredMaterial {
  need_id: string;
  name: string;
  material_type: "qualification" | "performance" | "template" | "other";
  description: string;
  mandatory: boolean;
  query: string;
  readiness: "ready" | "missing" | "unchecked";
  matched_material_ids: number[];
  matched_names: string[];
}

export interface V3BlueprintNodeSpec {
  chapter_type: string;
  scoring_refs: V3BlueprintScoringRef[];
  score_weight: number;
  required_materials: V3BlueprintRequiredMaterial[];
  format_template_text: string;
  writing_guidance: string;
  suggested_words: number;
}

export interface V3BlueprintNode {
  id: number;
  project_id: number;
  run_id: number;
  blueprint_generation_id: number;
  parent_id: number;
  level: number;
  sort_order: number;
  title: string;
  clause_ids_json: string;
  evidence_ids_json: string;
  node_source:
    | "system_root"
    | "tender_required"
    | "tender_outline"
    | "ai_suggested"
    | "user_added";
  suggestion_status: "pending" | "accepted" | "removed";
  is_required_file: boolean;
  is_user_added: boolean;
  is_ai_suggested: boolean;
  is_locked: boolean;
  spec?: V3BlueprintNodeSpec;
}

export interface V3BlueprintTraceItem {
  step_key: string;
  node: string;
  tool_name?: string;
  title: string;
  status: string;
  progress?: number;
  detail?: Record<string, unknown>;
  updated_at?: number;
}

export interface V3BlueprintScoringMatrixItem {
  score_id: string;
  item: string;
  score: string;
  score_numeric: number;
  covered: boolean;
  node_keys: string[];
  node_titles: string[];
}

export interface V3BlueprintMissingMaterial {
  name: string;
  material_type: string;
  mandatory: boolean;
  node_key: string;
  node_title: string;
}

export interface V3BlueprintCoverageReport {
  scoring_total: number;
  scoring_covered: number;
  scoring_coverage_pct: number;
  uncovered_scoring_items: string[];
  scoring_matrix: V3BlueprintScoringMatrixItem[];
  mandatory_total: number;
  mandatory_covered: number;
  uncovered_mandatory_items: string[];
  format_templates_extracted: number;
  materials_total: number;
  materials_ready: number;
  materials_missing: number;
  missing_materials_summary: V3BlueprintMissingMaterial[];
}

export interface V3AssociatedBidSummary {
  bid_project_id: number;
  generation_id: number;
  version: number;
  created_at: string;
}

export interface V3BlueprintData {
  status: BlueprintStatus;
  generation: null | {
    id: number;
    version?: number;
    status: BlueprintStatus;
    thread_id?: string;
    engine_version?: string;
    model?: string;
    node_count: number;
    warning_count: number;
    last_error: string;
    associated_bid_project_id: number;
    started_at?: string | null;
    completed_at?: string | null;
    created_at: string;
    updated_at: string;
  };
  nodes: V3BlueprintNode[];
  coverage_report?: V3BlueprintCoverageReport | null;
  traces?: V3BlueprintTraceItem[];
  progress?: number;
  langfuse_trace_url?: string;
  associated_bid_projects?: V3AssociatedBidSummary[];
}

export const useAnalysisProjects = () => {
  const [{ data, loading, error }, execute] = useAxios(
    { url: "/zb/v3/projects", method: "GET" },
    { manual: true, useCache: false, autoCancel: false },
  );
  return { data: data?.data, loading, error, execute };
};

export const useCreateAnalysisProject = () => {
  const [{ loading, error }, execute] = useAxios(
    { url: "/zb/v3/projects", method: "POST" },
    { manual: true },
  );
  return { loading, error, execute };
};

export const useAnalysisProject = (projectId: string) => {
  const [{ data, loading, error }, execute] = useAxios(
    { url: `/zb/v3/projects/${projectId}`, method: "GET" },
    { manual: true, useCache: false },
  );
  return { data: data?.data, loading, error, execute };
};

export const useAnalysisProgress = (projectId: string) => {
  const [{ data, loading, error }, execute] = useAxios(
    { url: `/zb/v3/projects/${projectId}/progress`, method: "GET" },
    { manual: true, useCache: false },
  );
  return { data: data?.data, loading, error, execute };
};

export interface V3DeleteImpact {
  bid_gen_projects: { id: number; name: string }[];
  bid_review_projects: { id: number; name: string }[];
}

export const useAnalysisDeleteImpact = () => {
  const [{ loading, error }, execute] = useAxios(
    { method: "GET" },
    { manual: true, useCache: false },
  );
  return { loading, error, execute };
};

export interface AnalysisAgentTraceItem {
  id: number;
  project_id: number;
  run_id: number;
  stage: string;
  step_key: string;
  node: string;
  tool_name: string;
  title: string;
  status: string; // running / done / warning / error
  detail?: Record<string, any>;
  created_at: string;
  updated_at: string;
}

export const useAnalysisTraces = (projectId: string) => {
  const [{ data, loading, error }, execute] = useAxios(
    { url: `/zb/v3/projects/${projectId}/traces`, method: "GET" },
    { manual: true, useCache: false },
  );
  return {
    traces: (data?.data?.items || []) as AnalysisAgentTraceItem[],
    loading,
    error,
    execute,
  };
};

export const useAnalysisMutation = () => {
  const [{ loading, error }, execute] = useAxios({}, { manual: true });
  return { loading, error, execute };
};
