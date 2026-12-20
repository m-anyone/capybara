import { readSetup, type ServiceSetupStatus } from "./serviceSetup.ts";
import { request, SessionError, withRequestId } from "./session.ts";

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

export type SetupStatus = ServiceSetupStatus<keyof typeof reasons>;

export function setupError(reason: SetupStatus["reason"], requestId?: string): string {
  return reason ? withRequestId(reasons[reason], requestId) : "";
}

export async function loadSetup(signal?: AbortSignal): Promise<SetupStatus | null> {
  return readSetup(await request(endpoint, "GET", undefined, signal), 200, "trafficSetup", reasons);
}

export async function startSetup(expected: TrafficSetupExpectation): Promise<SetupStatus | null> {
  if (!expectations.includes(expected)) throw new SessionError(400, "trafficSetup");
  // 202 表示请求已接收, 后续通过 GET 查询任务进度.
  return readSetup(await request(endpoint, "POST", { expected }), 202, "trafficSetup", reasons);
}
