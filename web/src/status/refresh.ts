import { setHostname, type HostnameSnapshot } from "../api/hostname.ts";
import { currentSession, logout, message, type Session } from "../api/session.ts";

const preference = "capybara.status.auto";
type Action = "poll" | "manual" | "logout" | { hostname: string; expected: HostnameSnapshot };

export function initialStatus() {
  let auto = true;
  // 浏览器禁用存储时, 开关在当前页面仍可用.
  try { auto = localStorage.getItem(preference) !== "off"; } catch { /* 保留默认值 */ }
  return { auto, refreshing: false, signingOut: false, error: "", updatedAt: new Date() };
}

export function createRefresh(
  auto: boolean,
  onChange: (session: Session | null, updatedAt: Date) => void,
  update: (patch: Partial<ReturnType<typeof initialStatus>>) => void,
) {
  let active: { action: Action; controller: AbortController } | undefined;
  let timer: ReturnType<typeof setInterval> | undefined;
  let feedback: ReturnType<typeof setTimeout> | undefined;
  let ended = false;
  let visible = true;

  function cancel() {
    clearTimeout(feedback);
    active?.controller.abort();
    active = undefined;
  }

  async function run(action: Action) {
    // 保存时取消旧状态请求, 保证迟到的响应不会覆盖新的设备名.
    if (typeof active?.action === "object") return;
    if (ended || active?.action === "logout" || active?.action === action) return;
    if (active && action === "poll") return;
    cancel();
    const controller = new AbortController();
    active = { action, controller };
    const started = performance.now();
    const reading = action === "manual" || action === "poll";
    update({ refreshing: reading, signingOut: action === "logout" });

    try {
      let session = null;
      if (action === "logout") await logout();
      else if (typeof action === "object") session = await setHostname(action.hostname, action.expected);
      else session = await currentSession(AbortSignal.any([controller.signal, AbortSignal.timeout(15_000)]));
      if (controller.signal.aborted) return;
      const updatedAt = new Date();
      if (session) update({ updatedAt, error: "" });
      else ended = true;
      onChange(session, updatedAt);
    } catch (cause) {
      if (typeof action === "object") throw cause;
      if (!controller.signal.aborted) update({ error: message(cause) });
    } finally {
      if (!controller.signal.aborted) {
        active = undefined;
        if (action === "logout") {
          update({ signingOut: false });
        } else if (reading && !ended) {
          // 回包后立即展示数据, 快速请求也让图标至少旋转一圈.
          const remaining = Math.max(0, 600 - (performance.now() - started));
          feedback = setTimeout(() => update({ refreshing: false }), remaining);
        }
      }
    }
  }

  function schedule(immediate = true) {
    clearInterval(timer);
    if (!visible || !auto || document.hidden) {
      if (active?.action === "poll" || (!visible && active?.action === "manual")) {
        cancel();
        update({ refreshing: false });
      }
      return;
    }
    if (immediate) void run("poll");
    timer = setInterval(() => void run("poll"), 5_000);
  }

  // 离开状态页时暂停读取, 保留用户的自动刷新偏好.
  function setVisible(next: boolean) {
    if (visible === next) return;
    visible = next;
    update({ error: "" });
    schedule();
  }

  function setAuto(enabled: boolean) {
    if (enabled === auto) return;
    auto = enabled;
    update({ auto });
    try { localStorage.setItem(preference, auto ? "on" : "off"); } catch { /* 仅保存于页面 */ }
    schedule();
  }

  function start() {
    // 初始会话已有设备状态, 仅恢复前台和重新打开开关时立即刷新.
    const onVisibility = () => schedule();
    document.addEventListener("visibilitychange", onVisibility);
    schedule(false);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      clearInterval(timer);
      cancel();
    };
  }

  return {
    start, setAuto, setVisible, refresh: () => run("manual"), signOut: () => run("logout"),
    rename: (hostname: string, expected: HostnameSnapshot) => run({ hostname, expected }),
  };
}
