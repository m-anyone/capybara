import { readJSON, request, responseError, SessionError } from "./session.ts";
import { validClock, validRouterTime } from "./time.ts";

export interface RebootPlan {
  enabled: boolean;
  time: string;
  days: number[];
}

export type CronIssue = "stopped" | "pending" | "missing";

export interface SavedPlan extends RebootPlan {
  cronIssue?: CronIssue;
  routerTime: string;
}

const endpoint = "/api/session/reboot-plan";

export function validPlan(plan: RebootPlan): boolean {
  if (typeof plan?.enabled !== "boolean" || !validClock(plan.time)) return false;
  // 使用 ISO 星期编号, 1 表示周一, 7 表示周日. 停用时仍保留完整计划.
  const days = plan.days;
  return Array.isArray(days) && days.length > 0 && days.length <= 7 && new Set(days).size === days.length
    && [...days].every(day => Number.isInteger(day) && day >= 1 && day <= 7);
}

async function readPlan(response: Response): Promise<SavedPlan | null> {
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "reboot");
  const plan = await readJSON<SavedPlan>(response, "reboot");
  if (!validPlan(plan) || !validRouterTime(plan.routerTime)
    || (plan.cronIssue !== undefined && !["stopped", "pending", "missing"].includes(plan.cronIssue))) {
    throw responseError(response, "reboot", 502);
  }
  return plan;
}

export async function loadPlan(signal?: AbortSignal): Promise<SavedPlan | null> {
  return readPlan(await request(endpoint, "GET", undefined, signal));
}

export async function savePlan(plan: RebootPlan): Promise<SavedPlan | null> {
  if (!validPlan(plan)) throw new SessionError(400, "reboot");
  // 显式选择可写字段, 路由器时间由服务端生成.
  const { enabled, time, days } = plan;
  return readPlan(await request(endpoint, "PUT", { enabled, time, days: [...days] }));
}

// 立即重启是独立操作, 确认后仅发送一次, 断线期间只检查设备状态.
export async function rebootNow(): Promise<true | null> {
  const response = await request("/api/session/reboot", "POST");
  if (response.status === 401) return null;
  if (response.status !== 202) throw responseError(response, "rebootNow");
  return true;
}
