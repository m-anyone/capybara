import { useCallback, useEffect, useRef, useState } from "react";
import { firmwareStatus, type FirmwareCommand, type FirmwareStatus } from "../../api/firmware";
import { message, SessionError } from "../../api/session";
import { capacity } from "../../format";

export function useFirmware(onChange: (session: null) => void) {
  const [status, setStatus] = useState<FirmwareStatus>();
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const task = useRef<AbortController | null>(null);

  const run = useCallback(async (...[action, snapshot]: [] | [FirmwareCommand["action"], FirmwareStatus]) => {
    if (task.current) return;
    const controller = new AbortController();
    const { signal } = controller;
    task.current = controller;
    setBusy(true);
    setNotice("");
    setError("");
    let command = action && snapshot ? { action, expected: snapshot.revision } : undefined;
    // 保留确认时的版本和容量. 中途打开系统页时, 用首次读到的安装状态作为基准.
    let target = action === "install" ? snapshot : undefined;
    const deadline = performance.now() + 5 * 60_000;
    try {
      while (!signal.aborted) {
        let result: FirmwareStatus | null | undefined;
        try {
          result = await firmwareStatus(command, AbortSignal.any([signal, AbortSignal.timeout(target ? 4000 : 15_000)]));
        } catch (cause) {
          if (signal.aborted) return;
          // 拒绝旧版本或系统忙时, 自动回读现场, 由用户核对后再次操作.
          if (command && cause instanceof SessionError && [412, 423].includes(cause.status)) {
            setNotice(message(cause));
            command = undefined;
            target = undefined;
            continue;
          }
          // 安装可能先于回包断网. 只重试读取, 直至新版本上线或超时.
          if (!target || (command && cause instanceof SessionError && ![0, 502, 504].includes(cause.status))) throw cause;
          if (command && snapshot) setStatus({ ...snapshot, state: "installing" });
        }
        if (signal.aborted) return;
        if (result === null) return onChange(null);
        if (result) {
          setStatus(result);
          if (result.state === "failed") return;
          if (target && result.current === target.latest) {
            if (target.rootBytes !== undefined && (result.rootBytes ?? 0) < target.rootBytes) {
              const actual = result.rootBytes === undefined ? "当前容量读取失败" : `当前 ${capacity(result.rootBytes)}`;
              return setNotice(`OpenWrt 已升级, 根文件系统容量恢复尚未确认. 升级前 ${capacity(target.rootBytes)}, ${actual}. 请核对系统日志.`);
            }
            return location.reload();
          }
          if (result.state === "installing") target ??= result;
          else if (target) return setNotice("路由器仍在运行原版本, 请核对固件和系统日志");
          else if (!["checking", "installingTool", "downloading"].includes(result.state)) return;
        }
        if (target && performance.now() >= deadline) return setError("暂时无法确认安装结果, 请检查连接后重新加载");
        command = undefined;
        await new Promise(resolve => setTimeout(resolve, target ? 3000 : 1200));
      }
    } catch (cause) {
      if (!signal.aborted) setError(message(cause));
    } finally {
      if (task.current === controller) {
        task.current = null;
        setBusy(false);
      }
    }
  }, [onChange]);

  // 打开系统页时接续服务器已有任务, 切换菜单时停止本页轮询.
  useEffect(() => {
    void run();
    return () => {
      task.current?.abort();
      task.current = null;
    };
  }, [run]);
  return { status, busy, notice, error, run };
}
