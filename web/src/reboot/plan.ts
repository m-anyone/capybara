import type { RebootPlan } from "../api/reboot";

export const weekdays = ["周一", "周二", "周三", "周四", "周五", "周六", "周日"];

export function samePlan(a: RebootPlan, b: RebootPlan) {
  return a.enabled === b.enabled && a.time === b.time
    && a.days.length === b.days.length && a.days.every(day => b.days.includes(day));
}

export function nextReboot(plan: RebootPlan, clock: Date): Date | null {
  if (!plan.enabled) return null;
  const [hours, minutes] = plan.time.split(":").map(Number);
  const next = new Date(clock);
  next.setUTCHours(hours, minutes, 0, 0);
  // 本分钟已开始时, 从下一个符合条件的日期计算.
  for (let index = 0; index <= 7; index++) {
    if (next > clock && plan.days.includes(next.getUTCDay() || 7)) return next;
    next.setUTCDate(next.getUTCDate() + 1);
  }
  return null;
}
