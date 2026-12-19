import type { WiFiNetwork, WiFiRadio } from "../api/wifi";
import { bandName } from "./labels";

export function WiFiConfirmation({ network, radios }: { network: WiFiNetwork; radios: WiFiRadio[] }) {
  return (
    <>
      <div className="wrap-anywhere">
        <strong className="wifi-name"><bdi>{network.ssid}</bdi></strong>
        <p className="text-sm text-muted">{bandName(network, radios)}</p>
      </div>
      <p>删除后将移除此 WiFi 的配置, 已连接的设备会断开. 此操作无法撤销.</p>
    </>
  );
}
