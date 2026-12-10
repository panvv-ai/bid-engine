export type FloatingPanelMode = "pinned" | "floating" | "collapsed";

export type FloatingPanelPreference = {
  mode: FloatingPanelMode;
  compact: boolean;
};

const STORAGE_KEY = "bid-engine.file-gen.floating-panel.pref";
const VALID_MODES: ReadonlySet<string> = new Set<FloatingPanelMode>([
  "pinned",
  "floating",
  "collapsed",
]);

/**
 * 读取标书生成详情页浮动功能面板的用户偏好。
 * 无记录、SSR 或存储损坏时返回 null（调用方按默认展开且钉住处理）。
 */
export function readFloatingPanelPreference(): FloatingPanelPreference | null {
  if (typeof window === "undefined") return null;
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object") return null;
    if (!VALID_MODES.has(String(parsed.mode))) return null;
    return {
      mode: parsed.mode as FloatingPanelMode,
      compact: Boolean(parsed.compact),
    };
  } catch {
    return null;
  }
}

/** 写入用户手动设置的浮动功能面板偏好；SSR 或存储异常时静默忽略。 */
export function writeFloatingPanelPreference(
  pref: FloatingPanelPreference,
): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(
      STORAGE_KEY,
      JSON.stringify({
        mode: pref.mode,
        compact: Boolean(pref.compact),
      }),
    );
  } catch {
    // 忽略隐私模式或配额导致的写入失败
  }
}
