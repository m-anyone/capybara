import type { CronIssue, RebootPlan, SavedPlan } from "../api/reboot";

export const weekdays = ["周一", "周二", "周三", "周四", "周五", "周六", "周日"];

export const cronIssues = {
  stopped: { label: "待启动", description: "cron 服务已停止或开机自启已关闭.", action: "启动并启用 cron" },
  pending: { label: "待迁移", description: "请迁移旧版计划, 以便系统忙时自动跳过定时重启.", action: "重试迁移" },
  missing: { label: "缺少系统组件", description: "请检查 OpenWrt 的 cron 服务及 crond, ucode, logger, date 和 reboot 命令.", action: "重试" },
} satisfies Record<CronIssue, { label: string; description: string; action: string }>;

export function samePlan(a: RebootPlan, b: RebootPlan) {
  return a.enabled === b.enabled && a.time === b.time
    && a.days.length === b.days.length && a.days.every(day => b.days.includes(day));
}

// 仅由用户提交表单时修复 cron. 关闭开关后始终允许保存停用计划.
export function planAction(saved: SavedPlan, draft: RebootPlan, review = false): string | null {
  if (!samePlan(saved, draft)) {
    if (draft.enabled && saved.cronIssue === "stopped") return "保存并启动 cron";
    return review ? "确认保存" : "保存";
  }
  return saved.cronIssue ? cronIssues[saved.cronIssue].action : null;
}

export function nextReboot(plan: RebootPlan & { cronIssue?: CronIssue }, clock: Date): Date | null {
  if (!plan.enabled || plan.cronIssue) return null;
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
