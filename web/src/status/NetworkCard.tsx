import { Card } from "@heroui/react";
import type { NetworkInterface } from "../api/session";
import { Icon } from "../components/Icon";
import { Indicator } from "./Indicator";
import { duration } from "../format";

interface Props {
  name: "LAN" | "WAN";
  info: NetworkInterface;
}

export function NetworkCard({ name, info }: Props) {
  const protocol = info.protocol === "static" ? "静态 IP" : info.protocol.toUpperCase();
  return (
    <Card className="status-card network">
      <Card.Title>
        <Icon name={name === "WAN" ? "globe" : "lan"} />
        {name === "WAN" ? "广域网" : "局域网"} <small>{name}</small>
        <Indicator up={info.up}>{info.up ? "已连接" : "未连接"}</Indicator>
      </Card.Title>
      <dl className="details">
        <div><dt>IPv4 地址</dt><dd>{info.address || "-"}</dd></div>
        <div><dt>连接协议</dt><dd>{protocol || "-"}</dd></div>
        <div><dt>网络设备</dt><dd>{info.device || "-"}</dd></div>
        <div><dt>连接时长</dt><dd>{info.up ? duration(info.uptime) : "-"}</dd></div>
      </dl>
    </Card>
  );
}
