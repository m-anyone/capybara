import { useEffect, useRef, useState } from "react";
import { loadRecovery, retryRecovery, type RecoveryStatus, type RecoveryTask } from "../api/recovery";
import { message, type SessionError } from "../api/session";

export function useRecovery(onChange: (session: null) => void) {
  const [status, setStatus] = useState<RecoveryStatus>();
  const [loadError, setLoadError] = useState("");
  const [failure, setFailure] = useState<{ id: RecoveryTask["id"]; text: string }>();
  const [sending, setSending] = useState<RecoveryTask["id"]>();
  const [attempt, setAttempt] = useState(0);
  const [hold, setHold] = useState("");
  const read = useRef<AbortController | null>(null);
  const write = useRef<AbortController | null>(null);

  function reload() {
    read.current?.abort();
    setAttempt(n => n + 1);
  }

  // 配置请求可能先于轮询发现未完成的导入. 一直保留保护, 直到新的查询确认已恢复.
  function pending(cause: SessionError) {
    setHold(message(cause));
    reload();
  }

  useEffect(() => {
    if (sending) return;
    const controller = new AbortController();
    read.current = controller;
    let timer: ReturnType<typeof setTimeout>;
    async function refresh() {
      if (document.hidden || controller.signal.aborted) return;
      let delay = 5000;
      try {
        const current = await loadRecovery(AbortSignal.any([controller.signal, AbortSignal.timeout(10_000)]));
        if (controller.signal.aborted) return;
        if (!current) return onChange(null);
        setStatus(current);
        setLoadError("");
        if (!current.tasks.some(task => task.id === "import")) setHold("");
        setFailure(prev => current.tasks.some(task => task.id === prev?.id && task.state !== "running") ? prev : undefined);
        if (!current.tasks.length) delay = 30_000;
        else if (current.tasks.some(task => task.state === "running")) delay = 1200;
      } catch (cause) {
        if (controller.signal.aborted) return;
        setLoadError(message(cause));
      }
      timer = setTimeout(refresh, delay);
    }
    function visible() {
      if (!document.hidden) reload();
    }
    document.addEventListener("visibilitychange", visible);
    void refresh();
    return () => {
      controller.abort();
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", visible);
    };
  }, [attempt, sending, onChange]);

  useEffect(() => () => { write.current?.abort(); }, []);

  async function retry(task: RecoveryTask) {
    if (!status || loadError || write.current || task.state === "running") return;
    // 提交时取消旧查询. 操作结束后只重读状态, 版本冲突交给用户重新确认.
    read.current?.abort();
    const controller = new AbortController();
    write.current = controller;
    setSending(task.id);
    setFailure(undefined);
    try {
      const current = await retryRecovery(task.id, status.revision, AbortSignal.any([controller.signal, AbortSignal.timeout(15_000)]));
      if (controller.signal.aborted) return;
      if (!current) return onChange(null);
      setStatus(current);
    } catch (cause) {
      if (!controller.signal.aborted) setFailure({ id: task.id, text: message(cause) });
    } finally {
      write.current = null;
      if (!controller.signal.aborted) {
        setSending(undefined);
        reload();
      }
    }
  }

  const tasks = status?.tasks ?? [];
  const importPending = hold || (tasks.some(task => task.id === "import") ? "配置恢复完成后可继续导入和导出." : "");
  return { tasks, sending, retry, failure, loadError, reload, importPending, pending };
}
