import { useEffect, useState } from "react";

export const pages = {
  status: { title: "状态", icon: "activity" },
  devices: { title: "连接设备", icon: "devices" },
  wifi: { title: "WiFi", icon: "wifi" },
  "reboot-plan": { title: "重启计划", icon: "calendar" },
  hosts: { title: "自定义 host", icon: "hosts" },
  speed: { title: "测速", icon: "speed" },
  logs: { title: "日志", icon: "logs" },
  system: { title: "系统", icon: "router" },
  settings: { title: "设置", icon: "settings" },
} as const;

export type Page = keyof typeof pages;
const narrowScreen = window.matchMedia("(max-width: 980px)");

function currentPage(): Page {
  const name = location.hash.slice(1);
  return Object.hasOwn(pages, name) ? name as Page : "status";
}

export function useNavigation() {
  const [page, setPage] = useState(currentPage);
  const [narrow, setNarrow] = useState(narrowScreen.matches);
  const [compact, setCompact] = useState(false);
  const [drawer, setDrawer] = useState(false);

  useEffect(() => {
    // 窄屏使用浮层, 返回宽屏时沿用原来的折叠状态.
    function resize() {
      setNarrow(narrowScreen.matches);
      setDrawer(false);
    }
    function navigate() {
      setPage(currentPage());
      setDrawer(false);
      window.scrollTo({ top: 0 });
    }
    narrowScreen.addEventListener("change", resize);
    window.addEventListener("hashchange", navigate);
    return () => {
      narrowScreen.removeEventListener("change", resize);
      window.removeEventListener("hashchange", navigate);
    };
  }, []);

  function select(next: Page) {
    setDrawer(false);
    if (next === page) window.scrollTo({ top: 0 });
    else location.hash = next;
  }

  return {
    page, select, drawer, collapsed: narrow ? !drawer : compact,
    toggle: () => narrow ? setDrawer(!drawer) : setCompact(!compact),
    close: () => setDrawer(false),
  };
}
