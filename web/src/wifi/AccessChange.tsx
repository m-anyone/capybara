import type { WiFiNetwork } from "../api/wifi";
import type { Access } from "./access";

export function AccessChange({ network, kind }: { network: WiFiNetwork; kind: Access }) {
  switch (kind) {
    case "isolate": return (
      <>
        <p>此 WiFi 将迁移到独立网段, 保留公网设置, 默认关闭有线 LAN 互访和管理页访问. 设备需要重新获取 IP 地址.</p>
        <p className="text-sm text-danger">请先使用有线连接管理路由器.</p>
      </>
    );
    case "admin": return network.admin ? (
      <p>此 WiFi 的设备将失去卡皮巴拉和 LuCI 的访问权限. 请先确认可以通过有线 LAN 管理路由器.</p>
    ) : (
      <p>此 WiFi 的设备将可以打开卡皮巴拉和 LuCI 的登录页. 请仅对可信网络开启.</p>
    );
    case "lan": return (
      <p>{network.lan
        ? "将关闭此 WiFi 与有线 LAN 的双向访问. 管理页权限保持不变."
        : "此 WiFi 和有线 LAN 中的设备将可以互相访问. 其他独立 WiFi 仍保持隔离."}</p>
    );
    case "internet": return <p>{network.internet ? "将关闭此 WiFi 的公网访问." : "将允许此 WiFi 访问公网."}</p>;
  }
}
