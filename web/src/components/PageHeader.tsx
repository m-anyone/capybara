import { Button, Tooltip } from "@heroui/react";
import type { ReactNode } from "react";
import { Icon } from "./Icon";
import { pages, type useNavigation } from "./navigation";

interface Props {
  navigation: ReturnType<typeof useNavigation>;
  children?: ReactNode;
}

// 页头统一管理页面标题和导航开关, 各页面提供右侧操作.
export function PageHeader({ navigation, children }: Props) {
  const { collapsed, narrow, drawer, toggle, setDrawer } = navigation;
  const label = collapsed ? "展开侧边栏" : "收起侧边栏";
  return (
    <header className="page-header">
      <div className="page-width header-inner">
        {narrow ? (
          <Button isIconOnly variant="ghost" className="sidebar-toggle" aria-label="打开主菜单"
            aria-haspopup="dialog" aria-expanded={drawer} onPress={() => setDrawer(true)}>
            <Icon name="menu" />
          </Button>
        ) : (
          <Tooltip delay={400}>
            <Button isIconOnly variant="ghost" className="sidebar-toggle" aria-label={label}
              aria-expanded={!collapsed} onPress={toggle}>
              <Icon name={collapsed ? "panelOpen" : "panelClose"} />
            </Button>
            <Tooltip.Content placement="bottom">{label}</Tooltip.Content>
          </Tooltip>
        )}
        <h1>{pages[navigation.page].title}</h1>
        {children}
      </div>
    </header>
  );
}
