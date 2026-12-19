import { Card, Chip } from "@heroui/react";
import { useRouterClock } from "../hooks/useRouterClock";
import type { SavedPlan } from "../api/reboot";
import { Icon } from "../components/Icon";
import { cronIssues, nextReboot, weekdays } from "./plan";

export function PlanSummary({ plan }: { plan: SavedPlan }) {
  const { clock, offset } = useRouterClock(plan.routerTime);
  const next = nextReboot(plan, clock);
  const issue = plan.cronIssue && cronIssues[plan.cronIssue];

  return (
    <Card className="plan-summary">
      <Card.Header>
        <Card.Title><Icon name="calendar" />下次重启</Card.Title>
        <Chip color={issue ? "warning" : plan.enabled ? "success" : "default"} variant="secondary">
          {issue?.label ?? (plan.enabled ? "已启用" : "已关闭")}
        </Chip>
      </Card.Header>
      {next ? (
        <div>
          <p className="next-time">{plan.time}</p>
          <p>{next.getUTCMonth() + 1} 月 {next.getUTCDate()} 日 {weekdays[(next.getUTCDay() + 6) % 7]}</p>
        </div>
      ) : <p className="text-muted">{issue?.description ?? "暂无安排"}</p>}
      <Card.Footer>
        <p><Icon name="clock" />路由器时间</p>
        <p>{clock.toISOString().slice(11, 19)} <span>{offset}</span></p>
      </Card.Footer>
    </Card>
  );
}
