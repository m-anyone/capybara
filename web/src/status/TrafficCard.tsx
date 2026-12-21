import { Card } from "@heroui/react";
import type { Session } from "../api/session";
import { formatBytes } from "../api/traffic";
import { Icon } from "../components/Icon";
import { windowMs, type Point } from "./history";
import { Trend } from "./Trend";

function count(value: number | undefined, unit: string) {
  return value !== undefined && Number.isSafeInteger(value) && value >= 0 ? `${value} ${unit}` : "—";
}

function speed(value?: number) {
  return value === undefined ? "—" : formatBytes(value) + "/s";
}

export function TrafficCard({ system, history }: { system: Session["system"]; history: Point[] }) {
  const rate = history.at(-1)!;
  // 上传和下载共用最近一分钟的峰值作为上限, 便于对比两个方向的速率.
  const ceiling = Math.max(1, ...history.map(point => Math.max(point.download ?? 0, point.upload ?? 0)));
  return (
    <Card className="status-card traffic-card">
      <Card.Title>
        <Icon name="exchange" />网络
        <span className="status-note">最近 {windowMs / 1000} 秒</span>
      </Card.Title>
      <dl className="network-metrics wan-rates" aria-label="WAN 网速">
        <div><dt data-series="download"><Icon name="download" />实时下载</dt><dd>{speed(rate.download)}</dd></div>
        <div><dt data-series="upload"><Icon name="upload" />实时上传</dt><dd>{speed(rate.upload)}</dd></div>
      </dl>
      <Trend history={history} series={["download", "upload"]} ceiling={ceiling} />
      <dl className="network-metrics status-footer">
        <div><dt><Icon name="wifi" />WiFi 网络</dt><dd>{count(system.wifiCount, "个")}</dd></div>
        <div><dt><Icon name="devices" />连接设备</dt><dd>{count(system.deviceCount, "台")}</dd></div>
      </dl>
    </Card>
  );
}
