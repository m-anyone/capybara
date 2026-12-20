import { readJSON, request, responseError, SessionError, validRequestId, withRequestId } from "./session.ts";

const endpoint = "/api/session/traffic-setup";
const expectations = ["missing", "stopped", "monthly", "mismatch"] as const;
export type TrafficSetupExpectation = typeof expectations[number];
const reasons = {
  "": "",
  install: "安装 nlbwmon 失败, 请检查路由器网络和软件源后重试",
  config: "保存流量统计或应用 nlbwmon 配置失败, 请检查系统日志后重试",
  start: "启动 nlbwmon 失败, 请检查系统日志后重试",
  timeout: "设置流量统计超时, 请稍后重试",
  unknown: "设置流量统计失败, 请稍后重试",
};

export type SetupStatus = {
  state: "idle" | "running" | "success" | "failed" | "changed";
  reason: keyof typeof reasons;
  requestId?: string;
};

export function setupError(reason: SetupStatus["reason"], requestId?: string): string {
  return reason ? withRequestId(reasons[reason], requestId) : "";
}

async function readSetup(response: Response, expected: 200 | 202): Promise<SetupStatus | null> {
  if (response.status === 401) return null;
  if (response.status !== expected) throw responseError(response, "trafficSetup");
  const data = await readJSON<SetupStatus>(response, "trafficSetup");
  // 只接收约定的状态和原因代码, 界面统一使用本地错误提示.
  if (!["idle", "running", "success", "failed", "changed"].includes(data?.state)
    || typeof data.reason !== "string" || !Object.hasOwn(reasons, data.reason)) {
    throw responseError(response, "trafficSetup", 0);
  }
  // 后台安装跨越多次轮询. 失败时使用创建任务的编号.
  const status: SetupStatus = { state: data.state, reason: data.reason };
  if (validRequestId(data.requestId)) status.requestId = data.requestId;
  return status;
}

export async function loadSetup(signal?: AbortSignal): Promise<SetupStatus | null> {
  return readSetup(await request(endpoint, "GET", undefined, signal), 200);
}

export async function startSetup(expected: TrafficSetupExpectation): Promise<SetupStatus | null> {
  if (!expectations.includes(expected)) throw new SessionError(400, "trafficSetup");
  // 202 表示请求已接收, 后续通过 GET 查询任务进度.
  return readSetup(await request(endpoint, "POST", { expected }), 202);
}
