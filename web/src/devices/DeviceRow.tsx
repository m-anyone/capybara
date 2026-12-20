import { Button } from "@heroui/react";
import type { Device } from "../api/devices";
import { Icon } from "../components/Icon";
import { duration } from "../format";
import { deviceBand } from "./connection";
import { DeviceLimitsPanel } from "./DeviceLimitsPanel";
import { DeviceTrafficPanel } from "./DeviceTrafficPanel";
import type { SessionExpired } from "./useDeviceList";

interface Props {
  device: Device;
  blocked: boolean;
  showBlocks: (target: Device | "list") => void;
  expanded: boolean;
  toggle: () => void;
  edit: (field: "hostname" | "ip" | "note") => void;
  onChange: SessionExpired;
}

const connections = {
  wifi: { title: "WiFi", icon: "wifi" },
  wired: { title: "有线", icon: "wired" },
  unknown: { title: "未知", icon: "lan" },
} as const;

export function DeviceRow({ device, blocked, showBlocks, expanded, toggle, edit, onChange }: Props) {
  const { mac, hostname, connection, ssid, signal, connectedSeconds, addresses, note } = device;
  const { title, icon } = connections[connection];
  const band = deviceBand(device);
  const ipAction = device.fixedIp ? "编辑固定 IP" : "设置固定 IP";
  return (
    <div className="device-entry" data-expanded={expanded}>
      <div className="device-line device-summary" onClick={toggle}>
        <div className="device-heading">
          <div className="device-name">
            <button type="button" className="device-identity" aria-expanded={expanded} aria-describedby={mac}>
              <Icon name="chevron" />
              <strong>{hostname || "未知设备"}</strong>
            </button>
            <span onClick={event => event.stopPropagation()}>
              <Button variant="ghost" size="sm" isIconOnly aria-label="编辑主机名" aria-describedby={mac}
                onPress={() => edit("hostname")}><Icon name="edit" /></Button>
            </span>
          </div>
          <small id={mac} className="pl-6">{mac.toUpperCase()}</small>
        </div>
        <div className="device-link">
          <span><Icon name={icon} />{band ? title + " " + band : title}</span>
          {(ssid || device.interface) && <small>{ssid || device.interface}</small>}
        </div>
        <div className="device-address">
          <div className="device-ip">
            <span>{addresses[0] || "-"}</span>
            <span title={ipAction} onClick={event => event.stopPropagation()}>
              <Button variant="ghost" size="sm" isIconOnly={!!device.fixedIp} aria-label={ipAction}
                aria-haspopup="dialog" aria-describedby={mac} onPress={() => edit("ip")}>
                {device.fixedIp ? <Icon name="edit" /> : "固定 IP"}
              </Button>
            </span>
          </div>
          {device.fixedIp && <small>{device.fixedIp === addresses[0] ? "已固定" : "固定 IP " + device.fixedIp}</small>}
          {addresses.length > 1 && <small>另有 {addresses.length - 1} 个地址</small>}
        </div>
        <div className="device-actions" onClick={event => event.stopPropagation()}>
          <div className="device-note">
            {note ? <span>{note}</span> : (
              <Button size="sm" variant="ghost" onPress={() => edit("note")}>添加备注<Icon name="edit" /></Button>
            )}
            {note && <Button variant="ghost" size="sm" isIconOnly aria-label="编辑备注"
              onPress={() => edit("note")}><Icon name="edit" /></Button>}
          </div>
          <Button size="sm" variant="ghost" className={blocked ? "text-muted" : "text-danger"}
            aria-haspopup="dialog" aria-describedby={mac} onPress={() => showBlocks(blocked ? "list" : device)}>
            {blocked ? "已拉黑" : "拉黑"}
          </Button>
        </div>
      </div>
      {expanded && (
        <div className="device-details">
          <dl className="device-facts">
            <div><dt>网络接口</dt><dd>{device.interface || "-"}</dd></div>
            {band && <div><dt>连接频段</dt><dd>{band}</dd></div>}
            {signal !== null && <div><dt>信号强度</dt><dd>{signal} dBm</dd></div>}
            {connectedSeconds !== null && <div><dt>连接时长</dt><dd>{duration(connectedSeconds)}</dd></div>}
            {addresses.length > 1 && <div className="device-addresses"><dt>全部 IP 地址</dt><dd>{addresses.join(", ")}</dd></div>}
          </dl>
          <DeviceLimitsPanel device={device} onChange={onChange} />
          <DeviceTrafficPanel device={device} onChange={onChange} />
        </div>
      )}
    </div>
  );
}
