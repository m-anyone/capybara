import { useEffect, useState } from "react";
import { loadLogs, setDebug, type LogSnapshot } from "../api/logs";
import { message, SessionError } from "../api/session";

export type LogList = ReturnType<typeof useLogs>;
export type OnExpire = (session: null) => void;

export function useLogs(active: boolean, onChange: OnExpire) {
  const [snapshot, setSnapshot] = useState<LogSnapshot>();
  const [updated, setUpdated] = useState<Date>();
  const [auto, setAuto] = useState(true);
  const [busy, setBusy] = useState(false);
  const [saving, setSaving] = useState(false);
  const [stale, setStale] = useState(false);
  const [error, setError] = useState("");
  const [saveError, setSaveError] = useState("");
  const [attempt, setAttempt] = useState(0);

  function refresh() {
    setAttempt(n => n + 1);
  }

  useEffect(() => {
    if (!active) {
      setSnapshot(undefined);
      setUpdated(undefined);
      setError("");
      setSaveError("");
      setStale(false);
      return;
    }
    // 变更调试模式期间中止在途读取, 保存完成后获取最新日志.
    if (saving) return;
    const controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(12_000)]);
    let feedback: ReturnType<typeof setTimeout>;
    async function read() {
      setBusy(true);
      try {
        const next = await loadLogs(signal);
        if (controller.signal.aborted) return;
        if (!next) return onChange(null);
        setSnapshot(next);
        setStale(false);
        setUpdated(new Date());
        setError("");
      } catch (cause) {
        if (!controller.signal.aborted) setError(message(cause));
      } finally {
        if (!controller.signal.aborted) feedback = setTimeout(() => setBusy(false), 450);
      }
    }
    void read();
    return () => { controller.abort(); clearTimeout(feedback); };
  }, [active, onChange, attempt, saving]);

  // 上一轮完成再排队, 标签页在后台时暂停读取.
  useEffect(() => {
    if (!active || !auto || saving || busy) return;
    function poll() {
      if (!document.hidden) refresh();
    }
    const timer = setTimeout(poll, 5000);
    document.addEventListener("visibilitychange", poll);
    return () => {
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", poll);
    };
  }, [active, auto, saving, busy]);

  async function toggleDebug(enabled: boolean) {
    if (saving || stale || !snapshot) return;
    setSaveError("");
    setSaving(true);
    try {
      const state = await setDebug(enabled, snapshot.debugUntil);
      if (!state) return onChange(null);
      setSnapshot(prev => prev && { ...prev, ...state });
    } catch (cause) {
      // 保存结束沿用页面的读取流程. 冲突后等成功取得最新时段, 再允许用户操作.
      if (cause instanceof SessionError && cause.status === 412) {
        setStale(true);
        refresh();
      }
      setSaveError(message(cause));
    } finally {
      setSaving(false);
    }
  }

  return { snapshot, updated, error, busy, auto, setAuto, refresh, saving, stale, saveError, toggleDebug };
}
