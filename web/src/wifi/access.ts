import type { WiFiNetwork } from "../api/wifi.ts";

export const permissions = [
  { key: "internet", label: "公网", title: "公网访问" },
  { key: "lan", label: "有线 LAN", title: "有线 LAN 互访" },
  { key: "admin", label: "管理页", title: "管理页访问" },
] as const;

export type Access = typeof permissions[number]["key"] | "isolate";

export function nextAccess(network: WiFiNetwork, kind: Access) {
  if (kind === "isolate") {
    return { internet: network.internet, lan: false, admin: false, title: "启用独立网段", button: "确认迁移" };
  }
  // 修改一项权限时保留另外两项的当前值.
  const next = { internet: network.internet, lan: !!network.lan, admin: !!network.admin };
  next[kind] = !next[kind];
  const toggle = next[kind] ? "开启" : "关闭";
  return { ...next, title: toggle + permissions.find(p => p.key === kind)!.title, button: "确认" + toggle };
}
