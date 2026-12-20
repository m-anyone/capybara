import { SessionError } from "../api/session.ts";
import { updateStatus, type UpdateCommand, type UpdateStatus } from "../api/update.ts";

// 每次只发送一次写请求. 重启可能中断回包, 后续只读取进度并核对实际运行的版本.
export async function followUpdate(
  command: UpdateCommand | undefined,
  signal: AbortSignal,
  report: (status: UpdateStatus) => void,
) {
  let expected = command?.action === "restart" ? command.version : undefined;
  const deadline = performance.now() + 120_000;
  while (!signal.aborted) {
    let status: UpdateStatus | null | undefined;
    try {
      status = await updateStatus(command, AbortSignal.any([signal, AbortSignal.timeout(expected ? 4000 : 15_000)]));
    } catch (cause) {
      // 已收到明确拒绝时直接提示. 服务启动期间允许短时断线及代理报错.
      if (!expected || (command && cause instanceof SessionError)) throw cause;
    }
    signal.throwIfAborted();
    if (status === null) return "expired";
    if (status) {
      report(status);
      // 重启前的空间复查也可能失败. 优先展示任务返回的具体原因.
      if (status.state === "failed") return "done";
      if (expected && status.current === expected) return "updated";
      if (status.state === "restarting") expected ??= status.latest;
      else if (expected) return "previous";
      else if (!["checking", "downloading"].includes(status.state)) return "done";
    }
    if (expected && performance.now() >= deadline) return "timeout";
    command = undefined;
    await new Promise(resolve => setTimeout(resolve, expected ? 2000 : 1000));
  }
}
