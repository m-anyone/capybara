import { Button, Dropdown } from "@heroui/react";
import { useEffect, useState } from "react";
import { Icon } from "./Icon";
import { isProxyPage, proxyPages, type ProxyPage, type useNavigation } from "./navigation";

const children = (Object.keys(proxyPages) as ProxyPage[]).map(key => ({
  key, title: key === "proxy" ? "概览" : proxyPages[key].title,
}));

export function ProxyMenu({ navigation }: { navigation: ReturnType<typeof useNavigation> }) {
  const { page, narrow, collapsed, select } = navigation;
  const active = isProxyPage(page);
  const [open, setOpen] = useState(active);
  useEffect(() => { if (isProxyPage(page)) setOpen(true); }, [page]);

  if (collapsed) return (
    <Dropdown>
      <Button isIconOnly variant={active ? "primary" : "ghost"} className="sidebar-item" aria-label="代理">
        <Icon name="exchange" />
      </Button>
      <Dropdown.Popover placement="right top" className="min-w-36">
        <Dropdown.Menu aria-label="代理">
          {children.map(({ key, title }) => (
            <Dropdown.Item key={key} id={key} textValue={title} onAction={() => select(key)}>
              {title}{page === key && <Icon name="check" />}
            </Dropdown.Item>
          ))}
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );

  // 手机抽屉展开后保留菜单, 选定子页再关闭. 桌面首次展开直接进入概览.
  function toggle() {
    setOpen(!open);
    if (!open && !narrow && !active) select("proxy");
  }
  return (
    <>
      <Button variant={active && !open ? "primary" : "ghost"} className="sidebar-item" aria-expanded={open}
        onPress={toggle} aria-controls={open ? "proxy-menu" : undefined}>
        <Icon name="exchange" />代理<span className={open ? "ml-auto rotate-90" : "ml-auto"}><Icon name="chevron" /></span>
      </Button>
      {open && (
        <div id="proxy-menu" role="group" aria-label="代理" className="flex flex-col gap-1 pl-8">
          {children.map(({ key, title }) => (
            <Button key={key} variant={page === key ? "primary" : "ghost"} className="sidebar-item"
              aria-current={page === key ? "page" : undefined} onPress={() => select(key)}>{title}</Button>
          ))}
        </div>
      )}
    </>
  );
}
