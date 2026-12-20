import { samePlan } from "../reboot/plan.ts";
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

// 核对失败时保留读到的系统计划, 让页面更新摘要并保留用户的草稿.
export class PlanCheckError extends Error {
  readonly actual?: SavedPlan;

  constructor(actual?: SavedPlan) {
    super(!actual ? "暂时无法确认保存结果, 请重新核对"
      : actual.cronIssue ? "请核对重启计划和 cron 服务状态"
      : "路由器上的计划与提交内容不同, 请核对后再保存");
    this.actual = actual;
  }
}

function confirmed(plan: RebootPlan, actual: SavedPlan | null) {
  if (actual && (actual.cronIssue || !samePlan(plan, actual))) throw new PlanCheckError(actual);
  return actual;
}

// 断线时写入可能已经完成. 自动核对和用户再次核对都只读取一次最新计划.
export async function checkPlan(plan: RebootPlan): Promise<SavedPlan | null> {
  let actual: SavedPlan | null;
  try {
    actual = await loadPlan();
  } catch {
    throw new PlanCheckError();
  }
  return confirmed(plan, actual);
}

export async function savePlan(plan: RebootPlan): Promise<SavedPlan | null> {
  if (!validPlan(plan)) throw new SessionError(400, "reboot");
  // 显式选择可写字段, 路由器时间由服务端生成.
  const { enabled, time, days } = plan;
  const submitted = { enabled, time, days: [...days] };
  let actual: SavedPlan | null;
  try {
    actual = await readPlan(await request(endpoint, "PUT", submitted, AbortSignal.timeout(60_000)));
  } catch (cause) {
    // 超时, 连接中断或响应损坏时回读计划. 保留服务端明确返回的冲突和回滚错误.
    if (cause instanceof SessionError && ![0, 408, 502, 504].includes(cause.status)) throw cause;
    return checkPlan(submitted);
  }
  return confirmed(submitted, actual);
}

// 立即重启是独立操作, 确认后仅发送一次, 断线期间只检查设备状态.
export async function rebootNow(): Promise<true | null> {
  const response = await request("/api/session/reboot", "POST");
  if (response.status === 401) return null;
  if (response.status !== 202) throw responseError(response, "rebootNow");
  return true;
}
