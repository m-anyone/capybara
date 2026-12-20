import { isRevision } from "./revision.ts";
import { readSetup } from "./serviceSetup.ts";
import { request, SessionError, withRequestId } from "./session.ts";

const endpoint = "/api/session/traffic-archive";
const reasons = {
  "": "",
  absent: "cron 中缺少每日流量归档任务.",
  stopped: "cron 服务未运行. 修复时将启动服务并设置开机自启.",
  disabled: "cron 服务的开机自启已关闭.",
  missing: "缺少 cron 或归档所需的系统命令. 请在 OpenWrt 中补齐后重新检查.",
  conflict: "归档任务已被手动修改或重复配置. 请在 LuCI 中核对计划任务后重新检查.",
  config: "流量统计配置或数据库路径异常. 请核对按天统计设置和持久存储路径.",
  unavailable: "暂时无法读取归档计划或服务状态.",
  timeout: "处理归档计划超时.",
  apply: "保存或启用归档计划失败, 请检查系统日志.",
  rollback: "恢复原归档计划失败, 请在 LuCI 中核对计划任务和 cron 服务状态.",
};

export interface ArchiveIssue {
  reason: Exclude<keyof typeof reasons, "">;
  retrying: boolean;
  revision: string;
}

// 归档计划和流量计数独立校验. 只有完整的告警才能用于后续确认.
export function archiveIssue(data?: ArchiveIssue): ArchiveIssue | undefined {
  if (!data || typeof data.reason !== "string" || !data.reason || !Object.hasOwn(reasons, data.reason)
    || typeof data.retrying !== "boolean" || !isRevision(data.revision)) return;
  return { reason: data.reason, retrying: data.retrying, revision: data.revision };
}

export function archiveError(reason: keyof typeof reasons, requestId?: string): string {
  return reason ? withRequestId(reasons[reason], requestId) : "";
}

export function archiveAction(reason: ArchiveIssue["reason"]) {
  return ["absent", "stopped", "disabled", "apply"].includes(reason) ? "修复归档计划" : "重新检查";
}

export async function loadArchiveRepair(signal?: AbortSignal) {
  return readSetup(await request(endpoint, "GET", undefined, signal), 200, "trafficArchive", reasons);
}

export async function startArchiveRepair(expected: string) {
  if (!isRevision(expected)) throw new SessionError(400, "trafficArchive");
  return readSetup(await request(endpoint, "POST", { expected }), 202, "trafficArchive", reasons);
}
