import { readJSON, request, responseError, SessionError, validRequestId, withRequestId } from "./session.ts";

const endpoint = "/api/session/update";
const states = ["idle", "checking", "available", "latest", "downloading", "ready", "restarting", "failed"] as const;
const reasons = {
  no_release: "GitHub 暂无正式版本, 请稍后再检查",
  rate_limit: "GitHub 请求次数已达上限, 请稍后重试",
  release: "发布文件或校验信息异常, 请检查 GitHub 发布记录",
  verification: "更新文件校验失败, 请重新下载",
  storage: "无法保存更新文件, 请检查剩余空间和目录权限",
  network: "连接 GitHub 失败, 请检查路由器网络后重试",
  restart: "服务重启失败, 请检查系统日志后重试",
  timeout: "更新超时, 请检查路由器网络后重试",
  rollback: "更新中断, 已自动恢复原版本, 可重新检查更新",
  install: "安装更新失败, 请检查系统日志后重试",
};

export type UpdateCommand = { action: "check" } | { action: "download" | "restart"; version: string };
export interface UpdateStatus {
  current: string;
  supported: boolean;
  state: typeof states[number];
  latest?: string;
  size?: number;
  downloaded?: number;
  reason?: keyof typeof reasons;
  requestId?: string;
}

export function updateError({ reason, requestId }: UpdateStatus) {
  return reason ? withRequestId(reasons[reason], requestId) : "";
}

function version(value?: string): value is string {
  return typeof value === "string" && /^\d+\.\d+\.\d+$/.test(value);
}

function validStatus(data: UpdateStatus) {
  if (!states.includes(data?.state) || typeof data.supported !== "boolean"
    || (data.current !== "" && !version(data.current))) return false;
  if (data.latest !== undefined && !version(data.latest)) return false;
  if (["available", "downloading", "ready", "restarting"].includes(data.state) && !data.latest) return false;
  if (data.state === "failed" && !data.reason) return false;
  if (data.reason !== undefined && (typeof data.reason !== "string" || !Object.hasOwn(reasons, data.reason))) return false;
  if (data.size !== undefined && (!Number.isSafeInteger(data.size) || data.size <= 0)) return false;
  return data.downloaded === undefined || (Number.isSafeInteger(data.downloaded)
    && data.downloaded >= 0 && data.size !== undefined && data.downloaded <= data.size);
}

// 仅提交操作和用户确认的版本号. 发布源和下载地址由路由器确定.
export async function updateStatus(command?: UpdateCommand, signal?: AbortSignal): Promise<UpdateStatus | null> {
  let body: UpdateCommand | undefined;
  if (command?.action === "check") body = { action: "check" };
  else if (command) {
    if (!["download", "restart"].includes(command.action) || !version(command.version)) throw new SessionError(400, "update");
    body = { action: command.action, version: command.version };
  }
  const response = await request(endpoint, body ? "POST" : "GET", body, signal);
  if (response.status === 401) return null;
  if (response.status !== (body ? 202 : 200)) throw responseError(response, "update");
  const data = await readJSON<UpdateStatus>(response, "update");
  if (!validStatus(data)) throw responseError(response, "update", 0);
  if (!validRequestId(data.requestId)) delete data.requestId;
  return data;
}
