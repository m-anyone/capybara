import type { WiFiNetwork } from "../src/api/wifi.ts";
import type { WiFiCheck } from "../src/api/wifiHealth.ts";
import { runtimeLabels } from "../src/wifi/runtime.ts";

// 本地演示只读取当前模拟快照. 频段故障和公网权限可在模拟页分别调整.
export function simulateHealth(network: WiFiNetwork): WiFiCheck[] {
  const checks: WiFiCheck[] = (network.runtime ?? []).map(({ radio, state }) => ({
    key: "radio", radio, detail: state === "running" ? "热点已启动, 正在提供无线接入." : runtimeLabels[state],
    status: state === "running" ? "pass" : state === "failed" ? "fail" : "unknown",
  }));
  const shared = { status: "unknown", detail: "请在 OpenWrt 中核对共享网段设置" } as const;
  checks.push(
    network.gateway ? { key: "bridge", status: "pass", detail: "网桥已启动, 网关为 " + network.gateway }
      : { key: "bridge", ...shared },
    network.gateway ? { key: "dhcp", status: "pass", detail: "dnsmasq 已加载此网段的地址池" }
      : { key: "dhcp", ...shared },
    network.internet ? { key: "dns", status: "pass", detail: "网关 DNS 已响应" }
      : { key: "dns", status: "skip", detail: "公网访问已关闭, 已跳过公网域名解析." },
    network.gateway ? { key: "firewall", status: "pass", detail: network.internet ? "已允许转发至 WAN" : "已按设置关闭公网转发" }
      : { key: "firewall", ...shared },
    network.internet ? { key: "internet", status: "pass", detail: "路由器已连接公网" }
      : { key: "internet", status: "skip", detail: "此热点已按设置关闭公网访问." },
  );
  return network.disabled ? checks.map(item => ({ ...item, status: "skip", detail: "此 WiFi 已停用" })) : checks;
}
