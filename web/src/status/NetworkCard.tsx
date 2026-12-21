import { Card } from "@heroui/react";
import type { Session } from "../api/session";
import { formatBytes } from "../api/traffic";
import { Icon } from "../components/Icon";
import { Indicator } from "./Indicator";
import { duration } from "../format";

interface Props {
  name: "LAN" | "WAN";
  system: Session["system"];
}

// 对应指标缺失时单独显示占位符, 保留有效的零值.
function count(value: number | undefined, unit: string) {
  return value !== undefined && Number.isSafeInteger(value) && value >= 0 ? `${value} ${unit}` : "—";
}

function speed(value?: number) {
  return value !== undefined && Number.isFinite(value) && value >= 0 ? formatBytes(value) + "/s" : "—";
}

export function NetworkCard({ name, system }: Props) {
  const info = name === "WAN" ? system.wan : system.lan;
  const rate = info.up ? info.rate : undefined;
  const protocol = info.protocol === "static" ? "静态 IP" : info.protocol.toUpperCase();
  return (
    <Card className="status-card network">
      <Card.Title>
        <Icon name={name === "WAN" ? "globe" : "lan"} />
        {name === "WAN" ? "广域网" : "局域网"} <small>{name}</small>
        <Indicator up={info.up}>{info.up ? "已连接" : "未连接"}</Indicator>
      </Card.Title>
      <dl className="network-metrics">
        {name === "WAN" ? (
          <>
            <div><dt><Icon name="download" />实时下载</dt><dd>{speed(rate?.download)}</dd></div>
            <div><dt><Icon name="upload" />实时上传</dt><dd>{speed(rate?.upload)}</dd></div>
          </>
        ) : (
          <>
            <div><dt><Icon name="wifi" />WiFi 网络</dt><dd>{count(system.wifiCount, "个")}</dd></div>
            <div><dt><Icon name="devices" />连接设备</dt><dd>{count(system.deviceCount, "台")}</dd></div>
          </>
        )}
      </dl>
      <dl className="details">
        <div><dt>IPv4 地址</dt><dd>{info.address || "-"}</dd></div>
        <div><dt>连接协议</dt><dd>{protocol || "-"}</dd></div>
        <div><dt>网络设备</dt><dd>{info.device || "-"}</dd></div>
        <div><dt>连接时长</dt><dd>{info.up ? duration(info.uptime) : "-"}</dd></div>
      </dl>
    </Card>
  );
}
