import { Button, Chip } from "@heroui/react";
import { deviceName, type Device } from "../api/devices";
import { formatBytes } from "../api/traffic";
import { Icon } from "../components/Icon";
import { deviceConnection } from "./connection";
import { lastOnline } from "./lastSeen";
import type { DeviceList } from "./useDeviceList";

interface Props {
  device: Device;
  list: DeviceList;
  onOpen: () => void;
}

export function DeviceRow({ device, list, onOpen }: Props) {
  const { mac, online, lastSeen, fixedIp } = device;
  const name = deviceName(device, mac.toUpperCase());
  const seen = !online && lastSeen ? lastOnline(lastSeen, list.routerTime, list.timeZone) : undefined;
  const address = online ? device.addresses[0] : device.lastAddresses?.[0];
  const { icon, label } = deviceConnection(device);
  const blocked = list.isBlocked(device);
  const traffic = device.traffic3d === undefined ? "—" : formatBytes(device.traffic3d);
  const description = [mac.toUpperCase(), label, address ?? fixedIp,
    "近3天流量 " + traffic, blocked && "已拉黑"]
    .filter(Boolean).join(" ");
  const summary = (
    <Button variant="ghost" fullWidth className="device-line device-summary" onPress={onOpen}
      aria-haspopup="dialog" aria-label={name} aria-describedby={"summary-" + mac}>
      <span className="device-heading">
        <span className="device-identity"><strong dir="auto">{name}</strong></span>
        {blocked && <Chip size="sm" variant="soft" color="danger">已拉黑</Chip>}
      </span>
      <span className="device-link"><Icon name={icon} />{label}</span>
      <span className="device-address">
        {address ? (online ? address : "上次 IP " + address) : fixedIp ? "固定 IP " + fixedIp : "—"}
      </span>
      <span className="device-traffic"><span>近3天 </span>{traffic}</span>
      {!online && <small className="device-seen">{seen
        ? <time dateTime={seen.iso} title={seen.absolute}>最后在线 {seen.relative}</time>
        : "暂无连接记录"}</small>}
      <Icon name="chevron" />
    </Button>
  );
  return <>{summary}<span hidden id={"summary-" + mac}>{description}</span></>;
}
