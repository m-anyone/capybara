import { Button, Chip, Dropdown, Separator } from "@heroui/react";
import { deviceName, type Device } from "../api/devices";
import { Icon } from "../components/Icon";
import { duration } from "../format";
import { deviceBand } from "./connection";
import { DeviceLimitsPanel } from "./DeviceLimitsPanel";
import { DeviceProxyPanel } from "./DeviceProxyPanel";
import { DeviceTrafficPanel } from "./DeviceTrafficPanel";
import { lastOnline } from "./lastSeen";
import type { SessionExpired } from "./useDeviceList";

export type DeviceAction = "alias" | "hostname" | "ip" | "forget";

interface Props {
  device: Device;
  routerTime?: string;
  timeZone?: string;
  blocked: boolean;
  showBlocks: (target: Device | "list") => void;
  expanded: boolean;
  toggle: () => void;
  edit: (field: DeviceAction) => void;
  onChange: SessionExpired;
}

const connections = {
  wifi: { title: "WiFi", icon: "wifi" },
  wired: { title: "有线", icon: "wired" },
  unknown: { title: "未知", icon: "lan" },
} as const;

export function DeviceRow({ device, routerTime, timeZone, blocked, showBlocks, expanded, toggle, edit, onChange }: Props) {
  const { mac, hostname, connection, ssid, signal, connectedSeconds, online, lastSeen, fixedIp } = device;
  const seen = !online && lastSeen ? lastOnline(lastSeen, routerTime, timeZone) : undefined;
  const canForget = !online && !blocked && !!device.forgetRevision;
  const addresses = online ? device.addresses : device.lastAddresses ?? [];
  const { title, icon } = connections[connection];
  const band = deviceBand(device);
  return (
    <div className="device-entry">
      <div className="device-line device-summary" onClick={toggle}>
        <div className="device-heading">
          <button type="button" className="device-identity" aria-expanded={expanded} aria-describedby={mac}>
            <Icon name="chevron" />
            <strong dir="auto">{deviceName(device)}</strong>
          </button>
          <small id={mac} className="pl-6">{mac.toUpperCase()}</small>
          {!online && <small className="pl-6">{seen
            ? <time dateTime={seen.iso} title={seen.absolute}>最后在线 {seen.relative}</time>
            : "暂无连接记录"}</small>}
          {blocked && <Chip className="ml-6 mt-1" size="sm" variant="soft" color="danger">已拉黑</Chip>}
        </div>
        <div className={online ? "device-link" : "device-link text-muted"}>
          <span><Icon name={icon} />{band ? title + " " + band : title}</span>
          {(ssid || device.interface) && <small>{!online && "上次 "}{ssid || device.interface}</small>}
        </div>
        <div className="device-address">
          {addresses.length > 0 || !fixedIp
            ? <span>{!online && addresses.length > 0 && "上次 IP "}{addresses[0] || "-"}</span>
            : <span>固定 IP {fixedIp}</span>}
          {fixedIp && addresses.length > 0 && <small>{online && fixedIp === addresses[0] ? "已固定" : "固定 IP " + fixedIp}</small>}
          {addresses.length > 1 && <small>另有 {addresses.length - 1} 个地址</small>}
        </div>
        {/* 菜单和弹窗操作独立于设备行的展开状态. */}
        <div className="device-actions" onClick={event => event.stopPropagation()}>
          {/* 名单或可清理状态变化时重建菜单, 使弹窗内新增的操作可聚焦并响应点击. */}
          <Dropdown key={blocked ? "blocked" : canForget ? "offline" : "standard"}>
            <Button isIconOnly variant="ghost" aria-label="更多" aria-describedby={mac}>
              <Icon name="more" />
            </Button>
            <Dropdown.Popover placement="bottom end" className="min-w-36">
              <Dropdown.Menu aria-label="设备操作">
                <Dropdown.Item onAction={() => edit("alias")}>{device.alias ? "修改设备别名" : "设置设备别名"}</Dropdown.Item>
                <Dropdown.Item onAction={() => edit("hostname")}>修改设备名</Dropdown.Item>
                <Dropdown.Item onAction={() => edit("ip")}>{device.fixedIp ? "编辑固定 IP" : "设置固定 IP"}</Dropdown.Item>
                <Separator />
                <Dropdown.Item className={blocked ? undefined : "text-danger"}
                  onAction={() => showBlocks(blocked ? "list" : device)}>
                  {blocked ? "查看黑名单" : "拉黑"}
                </Dropdown.Item>
                {canForget && (
                  <Dropdown.Item className="text-danger" onAction={() => edit("forget")}>忘记设备</Dropdown.Item>
                )}
              </Dropdown.Menu>
            </Dropdown.Popover>
          </Dropdown>
        </div>
      </div>
      {expanded && (
        <div className="device-details">
          <dl className="device-facts">
            {device.alias && hostname && <div className="col-span-full"><dt>设备名</dt><dd><bdi>{hostname}</bdi></dd></div>}
            {seen && <div className="col-span-full"><dt>最后在线</dt><dd><time dateTime={seen.iso}>{seen.absolute}</time></dd></div>}
            <div><dt>{online ? "网络接口" : "上次接口"}</dt><dd>{device.interface || "-"}</dd></div>
            {band && <div><dt>{online ? "连接频段" : "上次频段"}</dt><dd>{band}</dd></div>}
            {signal !== null && <div><dt>信号强度</dt><dd>{signal} dBm</dd></div>}
            {connectedSeconds !== null && <div><dt>连接时长</dt><dd>{duration(connectedSeconds)}</dd></div>}
            {addresses.length > 1 && <div className="device-addresses"><dt>{online ? "全部 IP 地址" : "上次 IP 地址"}</dt>
              <dd>{addresses.join(", ")}</dd></div>}
          </dl>
          <DeviceLimitsPanel device={device} onChange={onChange} />
          <DeviceProxyPanel device={device} onChange={onChange} />
          <DeviceTrafficPanel device={device} onChange={onChange} />
        </div>
      )}
    </div>
  );
}
