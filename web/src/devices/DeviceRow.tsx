import { Button, Chip, Dropdown, Separator } from "@heroui/react";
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
  edit: (field: "hostname" | "ip") => void;
  onChange: SessionExpired;
}

const connections = {
  wifi: { title: "WiFi", icon: "wifi" },
  wired: { title: "有线", icon: "wired" },
  unknown: { title: "未知", icon: "lan" },
} as const;

export function DeviceRow({ device, blocked, showBlocks, expanded, toggle, edit, onChange }: Props) {
  const { mac, hostname, connection, ssid, signal, connectedSeconds, addresses } = device;
  const { title, icon } = connections[connection];
  const band = deviceBand(device);
  return (
    <div className="device-entry">
      <div className="device-line device-summary" onClick={toggle}>
        <div className="device-heading">
          <button type="button" className="device-identity" aria-expanded={expanded} aria-describedby={mac}>
            <Icon name="chevron" />
            <strong>{hostname || "未知设备"}</strong>
          </button>
          <small id={mac} className="pl-6">{mac.toUpperCase()}</small>
          {blocked && <Chip className="ml-6 mt-1" size="sm" variant="soft" color="danger">已拉黑</Chip>}
        </div>
        <div className="device-link">
          <span><Icon name={icon} />{band ? title + " " + band : title}</span>
          {(ssid || device.interface) && <small>{ssid || device.interface}</small>}
        </div>
        <div className="device-address">
          <span>{addresses[0] || "-"}</span>
          {device.fixedIp && <small>{device.fixedIp === addresses[0] ? "已固定" : "固定 IP " + device.fixedIp}</small>}
          {addresses.length > 1 && <small>另有 {addresses.length - 1} 个地址</small>}
        </div>
        {/* 菜单和弹窗操作独立于设备行的展开状态. */}
        <div className="device-actions" onClick={event => event.stopPropagation()}>
          <Dropdown>
            <Button isIconOnly variant="ghost" aria-label="更多" aria-describedby={mac}>
              <Icon name="more" />
            </Button>
            <Dropdown.Popover placement="bottom end" className="min-w-36">
              <Dropdown.Menu aria-label="设备操作">
                <Dropdown.Item onAction={() => edit("hostname")}>修改设备名</Dropdown.Item>
                <Dropdown.Item onAction={() => edit("ip")}>{device.fixedIp ? "编辑固定 IP" : "设置固定 IP"}</Dropdown.Item>
                <Separator />
                <Dropdown.Item className={blocked ? undefined : "text-danger"}
                  onAction={() => showBlocks(blocked ? "list" : device)}>
                  {blocked ? "查看黑名单" : "拉黑"}
                </Dropdown.Item>
              </Dropdown.Menu>
            </Dropdown.Popover>
          </Dropdown>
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
