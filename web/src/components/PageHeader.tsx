import { Button, Tooltip } from "@heroui/react";
import type { ReactNode } from "react";
import { Icon } from "./Icon";

interface Props {
  title: string;
  collapsed: boolean;
  onToggle: () => void;
  children?: ReactNode;
}

// 页面只提供标题和右侧操作, 布局与侧栏开关由公共页头统一管理.
export function PageHeader({ title, collapsed, onToggle, children }: Props) {
  const label = collapsed ? "展开侧边栏" : "收起侧边栏";
  return (
    <header className="page-header">
      <div className="page-width header-inner">
        <Tooltip delay={400}>
          <Button isIconOnly variant="ghost" className="sidebar-toggle" aria-label={label} onPress={onToggle}>
            <Icon name={collapsed ? "panelOpen" : "panelClose"} />
          </Button>
          <Tooltip.Content placement="bottom">{label}</Tooltip.Content>
        </Tooltip>
        <h1>{title}</h1>
        {children}
      </div>
    </header>
  );
}
