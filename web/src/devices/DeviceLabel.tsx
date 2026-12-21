import { deviceName, type Device } from "../api/devices";

// 同名设备通过 MAC 区分. 隔离别名的书写方向, 保持地址从左向右显示.
export function DeviceLabel({ device }: { device: Device }) {
  return <span className="wrap-anywhere"><bdi>{deviceName(device)}</bdi> · {device.mac.toUpperCase()}</span>;
}
