import { Alert } from "@heroui/react";
import type { RebootPlan } from "../api/reboot";
import { weekdays } from "./plan";

export function PlanConflict({ title, saved }: { title: string; saved: RebootPlan }) {
  const days = saved.days.length === 7 ? "每天" : weekdays.filter((_, i) => saved.days.includes(i + 1)).join(", ");
  return (
    <Alert status="warning" className="plan-conflict mt-4 gap-2 rounded-xl bg-warning-soft shadow-none">
      <Alert.Indicator />
      <Alert.Content className="gap-1">
        <Alert.Title className="text-balance">{title}</Alert.Title>
        <Alert.Description className="text-foreground tabular-nums">
          当前计划 {saved.enabled ? "已启用" : "已关闭"} · {saved.time} · {days}
        </Alert.Description>
      </Alert.Content>
    </Alert>
  );
}
