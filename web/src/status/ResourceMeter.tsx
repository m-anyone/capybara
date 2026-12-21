import { Card, Meter } from "@heroui/react";
import type { Session } from "../api/session";
import { Icon } from "../components/Icon";
import { memory } from "../format";
import type { Point } from "./history";
import { Trend } from "./Trend";

interface Props {
  metric: "cpu" | "memory";
  system: Session["system"];
  history: Point[];
}

export function ResourceMeter({ metric, system, history }: Props) {
  const cpu = metric === "cpu";
  const label = cpu ? "CPU 使用率" : "内存使用率";
  const percent = history.at(-1)![metric];
  const cores = system.cpuCores ?? 0;
  const used = system.memoryTotal - system.memoryAvailable;
  const title = (
    <Card.Title>
      <Icon name={metric} />{label}
      {cpu && Number.isSafeInteger(cores) && cores > 0 && <span className="status-note">{cores} 核</span>}
      {!cpu && percent !== undefined && <span className="status-note">{memory(used)} / {memory(system.memoryTotal)}</span>}
    </Card.Title>
  );
  const trend = <Trend history={history} series={[metric]} />;
  if (percent === undefined) {
    return (
      <Card className="status-card resource-card">
        {title}
        <div className="resource-value"><span className="text-muted">暂不可用</span>{trend}</div>
      </Card>
    );
  }

  const value = cpu ? Math.round(percent * 10) / 10 : Math.round(percent);
  return (
    <Card className="status-card resource-card">
      <Meter value={cpu ? percent : used} maxValue={cpu ? 100 : system.memoryTotal}
        aria-label={label} valueLabel={`${value}%`}>
        {title}
        <div className="resource-value">
          <Meter.Output>{value}<small>%</small></Meter.Output>
          {trend}
        </div>
      </Meter>
    </Card>
  );
}
