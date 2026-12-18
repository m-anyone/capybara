import { Button, Spinner, Tooltip } from "@heroui/react";
import { Icon } from "./Icon";
import { pages, type Page, type useNavigation } from "./navigation";

const version = import.meta.env.VITE_CAPYBARA_VERSION || "开发版";

interface Props {
  navigation: ReturnType<typeof useNavigation>;
  signingOut: boolean;
  onSignOut: () => void;
}

export function Sidebar({ navigation, signingOut, onSignOut }: Props) {
  const { page, collapsed, drawer, select, close } = navigation;
  return (
    <aside className="sidebar" data-collapsed={collapsed} data-drawer={drawer}>
      <div className="sidebar-brand">
        <img src="/capybara.svg" width="38" height="38" alt="卡皮巴拉" />
        {!collapsed && !drawer && (
          <div className="sidebar-title">
            <span>卡皮巴拉</span>
            <small className="sidebar-version" title={version}>{version}</small>
          </div>
        )}
      </div>
      {drawer && <div className="sidebar-shade" onClick={close} />}
      <nav aria-label="主菜单">
        {(Object.keys(pages) as Page[]).map(key => {
          const { title, icon } = pages[key];
          return (
            <Tooltip key={key} isDisabled={!collapsed} delay={250}>
              <Button className="menu-item" variant={page === key ? "primary" : "ghost"}
                aria-label={title} onPress={() => select(key)}>
                <Icon name={icon} />{!collapsed && title}
              </Button>
              <Tooltip.Content placement="right">{title}</Tooltip.Content>
            </Tooltip>
          );
        })}
        <Tooltip isDisabled={!collapsed} delay={250}>
          <Button className="menu-item menu-logout" variant="ghost" aria-label="退出登录"
            onPress={onSignOut} isPending={signingOut}>
            {signingOut ? <Spinner size="sm" aria-hidden /> : <Icon name="logout" />}
            {!collapsed && "退出登录"}
          </Button>
          <Tooltip.Content placement="right">退出登录</Tooltip.Content>
        </Tooltip>
      </nav>
    </aside>
  );
}
