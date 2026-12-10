import axios from "axios";

export type AskScopeType = "intel" | "analysis" | "global";
export type AskMode = "auto" | "go_nogo" | "doc_qa" | "workspace_action";

export interface AskSessionItem {
  id: number;
  session_id: string;
  user_id: number;
  company_id: number;
  scope_type: AskScopeType;
  scope_id: number;
  title: string;
  create_time: number;
  update_time: number;
}

export interface AskCitation {
  ref_id: string;
  source_type:
    | "tender_page"
    | "tender_table"
    | "tender_clause"
    | "company_material"
    | "intel_notice";
  target_id: number;
  page_no?: number | null;
  title: string;
  snippet: string;
  meta?: {
    material_type?: string;
    valid_to?: string | null;
    expired?: boolean;
    contract_amount?: number | null;
    url?: string;
  };
}

export interface AskPendingAction {
  tool_call_id: string;
  tool_name:
    | "add_analysis_follow"
    | "create_bid_from_blueprint"
    | "trigger_intel_parse";
  title: string;
  summary: string;
  args: Record<string, any>;
}

export interface AskMessage {
  id: string;
  role: "user" | "assistant";
  content: string;
  citations?: AskCitation[];
}

export interface AskMemoryItem {
  key: string;
  category: "redline" | "industry" | "preference" | "company_profile";
  category_label: string;
  content: string;
  updated_at: string;
}

export interface AskSessionMessagesData {
  session: AskSessionItem;
  messages: AskMessage[];
  pending_action: AskPendingAction | null;
  running_summary: string;
}

export interface AskStreamCallbacks {
  onSession?: (_data: {
    session_id: string;
    title: string;
    scope_type: AskScopeType;
    scope_id: number;
  }) => void;
  onToolStatus?: (_data: {
    tool: string;
    status: string;
    message: string;
  }) => void;
  onToken?: (_delta: string) => void;
  onCitations?: (_data: {
    citations: AskCitation[];
    cleaned_answer?: string;
    changed?: boolean;
  }) => void;
  onActionRequired?: (_pending: AskPendingAction) => void;
  onMemorySaved?: (_memory: AskMemoryItem) => void;
  onDone?: (_data: {
    session_id?: string;
    interrupted?: boolean;
    answer?: string;
    citations?: AskCitation[];
  }) => void;
  onError?: (_message: string) => void;
}

const API_BASE = "/api";

export async function listAskSessions(params?: {
  scope_type?: AskScopeType;
  scope_id?: number;
  limit?: number;
}): Promise<AskSessionItem[]> {
  const res = await axios.get(`${API_BASE}/zb/ask/sessions`, { params });
  return (res?.data?.data?.items || []) as AskSessionItem[];
}

export async function getAskSessionMessages(
  sessionId: string,
): Promise<AskSessionMessagesData> {
  const res = await axios.get(
    `${API_BASE}/zb/ask/sessions/${encodeURIComponent(sessionId)}/messages`,
  );
  return res?.data?.data as AskSessionMessagesData;
}

export async function deleteAskSession(sessionId: string): Promise<void> {
  await axios.delete(
    `${API_BASE}/zb/ask/sessions/${encodeURIComponent(sessionId)}`,
  );
}

export async function listAskMemories(): Promise<AskMemoryItem[]> {
  const res = await axios.get(`${API_BASE}/zb/ask/memories`);
  return (res?.data?.data?.items || []) as AskMemoryItem[];
}

export async function upsertAskMemory(payload: {
  key?: string;
  category: AskMemoryItem["category"];
  content: string;
}): Promise<AskMemoryItem> {
  const res = await axios.post(`${API_BASE}/zb/ask/memories`, payload);
  return res?.data?.data?.item as AskMemoryItem;
}

export async function deleteAskMemory(key: string): Promise<void> {
  await axios.delete(`${API_BASE}/zb/ask/memories/${encodeURIComponent(key)}`);
}

export async function syncAnalysisTenderIndex(projectId: number): Promise<{
  upserted: number;
  embedded: number;
  embedding_dim: number;
}> {
  const res = await axios.post(
    `${API_BASE}/zb/v3/projects/${projectId}/sync-index`,
  );
  return res?.data?.data;
}

async function consumeAskSSE(
  url: string,
  payload: Record<string, any>,
  callbacks: AskStreamCallbacks,
  signal?: AbortSignal,
): Promise<void> {
  const res = await fetch(url, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      Accept: "text/event-stream",
    },
    credentials: "include",
    body: JSON.stringify(payload),
    signal,
  });

  const contentType = res.headers.get("content-type") || "";
  if (!res.ok || !contentType.includes("text/event-stream")) {
    let errMsg = `请求失败（HTTP ${res.status}）`;
    try {
      const json = await res.json();
      errMsg = json?.message || json?.msg || errMsg;
    } catch {
      const txt = await res.text().catch(() => "");
      if (txt) errMsg = txt.slice(0, 200);
    }
    callbacks.onError?.(errMsg);
    return;
  }

  if (!res.body) {
    callbacks.onError?.("流式响应为空，请重试");
    return;
  }

  const reader = res.body.getReader();
  const decoder = new TextDecoder("utf-8");
  let buffer = "";
  let currentEvent = "message";
  let dataLines: string[] = [];

  const dispatchEvent = () => {
    if (dataLines.length === 0) return;
    const raw = dataLines.join("\n").trim();
    const evt = currentEvent || "message";
    currentEvent = "message";
    dataLines = [];
    if (!raw) return;

    let parsed: any = null;
    try {
      parsed = JSON.parse(raw);
    } catch {
      return;
    }

    switch (evt) {
      case "session":
        callbacks.onSession?.(parsed);
        break;
      case "tool_status":
        callbacks.onToolStatus?.(parsed);
        break;
      case "token":
        if (typeof parsed?.delta === "string") {
          callbacks.onToken?.(parsed.delta);
        }
        break;
      case "citations":
        callbacks.onCitations?.(parsed);
        break;
      case "action_approval_required":
        if (parsed?.pending_action) {
          callbacks.onActionRequired?.(parsed.pending_action);
        }
        break;
      case "memory_saved":
        if (parsed?.memory) {
          callbacks.onMemorySaved?.(parsed.memory);
        }
        break;
      case "done":
        callbacks.onDone?.(parsed);
        break;
      case "error":
        callbacks.onError?.(parsed?.message || "对话处理失败");
        break;
      default:
        break;
    }
  };

  while (true) {
    const { done, value } = await reader.read();
    if (done) {
      if (buffer.trim()) {
        buffer += "\n\n";
      }
      break;
    }
    buffer += decoder.decode(value, { stream: true });
    let newlineIdx = buffer.indexOf("\n");
    while (newlineIdx !== -1) {
      const line = buffer.slice(0, newlineIdx).replace(/\r$/, "");
      buffer = buffer.slice(newlineIdx + 1);
      if (line === "") {
        dispatchEvent();
      } else if (line.startsWith(":")) {
        // SSE heartbeat comment
      } else if (line.startsWith("event:")) {
        currentEvent = line.slice(6).trim();
      } else if (line.startsWith("data:")) {
        dataLines.push(line.slice(5).trimStart());
      }
      newlineIdx = buffer.indexOf("\n");
    }
  }
  dispatchEvent();
}

export async function streamAskChat(
  req: {
    session_id?: string;
    scope_type: AskScopeType;
    scope_id?: number;
    message: string;
    mode?: AskMode;
  },
  callbacks: AskStreamCallbacks,
  signal?: AbortSignal,
): Promise<void> {
  await consumeAskSSE(`${API_BASE}/zb/ask/chat`, req, callbacks, signal);
}

export async function streamAskResume(
  req: {
    session_id: string;
    approved: boolean;
    edited_args?: Record<string, any>;
  },
  callbacks: AskStreamCallbacks,
  signal?: AbortSignal,
): Promise<void> {
  await consumeAskSSE(`${API_BASE}/zb/ask/resume`, req, callbacks, signal);
}
