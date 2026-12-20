import { Button, Spinner, type ButtonProps } from "@heroui/react";
import { useEffect, useRef, useState } from "react";
import { message } from "../api/session";

interface SetupState {
  state: "idle" | "running" | "success" | "failed" | "changed";
  reason: string;
  requestId?: string;
}

interface Props<T extends SetupState> {
  description: string;
  action: string;
  check: (signal: AbortSignal) => Promise<T | null>;
  start: () => Promise<T | null>;
  explain: (reason: T["reason"], requestId?: string) => string;
  onReady: (state: "success" | "changed") => void;
  onChange: (session: null) => void;
}

interface SetupButtonProps extends Pick<ButtonProps, "onPress" | "size" | "type" | "isDisabled"> {
  action: string;
  busy: boolean;
}

// cron 通过计划表单同步修复, 其它安装任务在后台执行. 两类操作共用提交状态.
export function ServiceSetupButton({ action, busy, ...props }: SetupButtonProps) {
  return (
    <Button {...props} isPending={busy}>
      {busy && <Spinner size="sm" color="current" />}{busy ? "正在处理" : action}
    </Button>
  );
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
        if (result.state === "success" || result.state === "changed") return onReady(result.state);
        setError(explain(result.reason, result.requestId) || "任务已中断, 请重试");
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
      if (result.state === "success" || result.state === "changed") return onReady(result.state);
      if (result.state === "running") setBusy(true);
      else setError(explain(result.reason, result.requestId) || "启动失败, 请重试");
    } catch (cause) {
      setError(message(cause));
    } finally {
      sending.current = false;
    }
  }

  return (
    <div className="flex flex-wrap items-center justify-between gap-3 text-sm">
      <p className={error ? "text-danger" : "text-muted"}>{error || (busy ? "正在设置服务, 完成后自动刷新" : description)}</p>
      <ServiceSetupButton size="sm" busy={busy} onPress={submit} action={error ? "重试" : action} />
    </div>
  );
}
