import { Button, Spinner } from "@heroui/react";
import { useEffect, useRef, useState } from "react";
import { message } from "../api/session";

interface SetupState {
  state: "idle" | "running" | "success" | "failed";
  reason: string;
}

interface Props<T extends SetupState> {
  description: string;
  action: string;
  check: (signal: AbortSignal) => Promise<T | null>;
  start: () => Promise<T | null>;
  explain: (reason: T["reason"]) => string;
  onReady: () => void;
  onChange: (session: null) => void;
}

// 打开时可以接续后台任务. 只有点击按钮才会发起系统变更, 轮询仅查询状态.
export function ServiceSetup<T extends SetupState>({ description, action, check, start, explain, onReady, onChange }: Props<T>) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const sending = useRef(false);

  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      try {
        const result = await check(AbortSignal.any([controller.signal, AbortSignal.timeout(8000)]));
        if (controller.signal.aborted || sending.current) return;
        if (!result) return onChange(null);
        if (result.state === "running") {
          if (busy) timer = setTimeout(poll, 1200);
          else setBusy(true);
          return;
        }
        if (!busy) return;
        if (result.state === "success") return onReady();
        setError(explain(result.reason) || "任务已中断, 请重试");
        setBusy(false);
      } catch (cause) {
        if (busy && !controller.signal.aborted) {
          setError(message(cause));
          setBusy(false);
        }
      }
    }
    void poll();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [busy, check, explain, onChange, onReady]);

  async function submit() {
    if (busy || sending.current) return;
    sending.current = true;
    setError("");
    try {
      const result = await start();
      if (!result) return onChange(null);
      if (result.state === "success") return onReady();
      if (result.state === "running") setBusy(true);
      else setError(explain(result.reason) || "启动失败, 请重试");
    } catch (cause) {
      setError(message(cause));
    } finally {
      sending.current = false;
    }
  }

  return (
    <div className="flex flex-wrap items-center justify-between gap-3 text-sm">
      <p className={error ? "text-danger" : "text-muted"}>{error || (busy ? "正在设置服务, 完成后自动刷新" : description)}</p>
      <Button size="sm" isPending={busy} onPress={submit}>
        {busy && <Spinner size="sm" color="current" />}{busy ? "正在处理" : error ? "重试" : action}
      </Button>
    </div>
  );
}
