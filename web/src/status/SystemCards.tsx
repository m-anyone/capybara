import { Card, Meter } from "@heroui/react";
import type { Session } from "../api/session";
import { Icon } from "../components/Icon";
import { memory } from "../format";

export function SystemCards({ system }: { system: Session["system"] }) {
  // Linux 的可用内存包含可回收缓存, 更接近实际剩余容量.
  const used = system.memoryTotal - system.memoryAvailable;
  const percent = Math.round(100 * used / system.memoryTotal);
  return (
    <>
      <Card className="status-card">
        <Card.Title><Icon name="router" />系统信息</Card.Title>
        <dl className="details">
          <div><dt>设备型号</dt><dd>{system.model || "未知"}</dd></div>
          <div><dt>固件版本</dt><dd>OpenWrt {system.version}</dd></div>
          <div><dt>内核版本</dt><dd>{system.kernel || "未知"}</dd></div>
          <div><dt>目标平台</dt><dd>{system.target || "未知"}</dd></div>
        </dl>
      </Card>
      <Card className="status-card resources">
        <Card.Title><Icon name="cpu" />资源使用</Card.Title>
        <div className="memory-heading">
          <span>内存使用率 <strong>{percent}%</strong></span>
          <span>{memory(used)} / {memory(system.memoryTotal)}</span>
        </div>
        <Meter value={used} maxValue={system.memoryTotal} aria-label="内存使用率">
          <Meter.Track><Meter.Fill /></Meter.Track>
        </Meter>
        <h4>平均负载</h4>
        <dl className="load-average">
          {[1, 5, 15].map((minutes, i) => (
            <div key={minutes}><dt>{minutes} 分钟</dt><dd>{system.load?.[i]?.toFixed(2) ?? "-"}</dd></div>
          ))}
        </dl>
      </Card>
    </>
  );
}
