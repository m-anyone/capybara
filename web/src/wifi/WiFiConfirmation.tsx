import { AccessChange } from "./AccessChange";
import type { WiFiAction } from "./actions";

export function WiFiConfirmation({ action }: { action: WiFiAction }) {
  if (action.kind === "add" || action.kind === "bands" || action.kind === "edit") return null;
  const { network } = action;
  if (action.kind === "power" && action.enabled) return (
    <>
      <p>将按已保存的频段和访问权限启用此 WiFi.</p>
      {network.encryption === "none" && <p className="text-sm text-danger">此 WiFi 为开放网络, 附近的设备可以直接连接.</p>}
    </>
  );
  if (action.kind === "power" || action.kind === "delete") return (
    <p>{action.kind === "delete"
      ? "删除后, 此 WiFi 的配置将被移除, 已连接的设备会断开."
      : "停用后, 已连接的设备会断开. WiFi 名称, 密码和访问权限将保留."}</p>
  );
  return <AccessChange kind={action.kind} network={network} />;
}
