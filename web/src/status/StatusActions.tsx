import { Button, Label, Switch } from "@heroui/react";
import { Icon } from "../components/Icon";
import type { useStatus } from "./useStatus";

const time = new Intl.DateTimeFormat("zh-CN", { timeStyle: "medium", hourCycle: "h23" });

export function StatusActions({ status }: { status: ReturnType<typeof useStatus> }) {
  return (
    <div className="status-actions">
      <time dateTime={status.updatedAt.toISOString()}>{time.format(status.updatedAt)} 更新</time>
      <Switch isSelected={status.auto} onChange={status.setAuto} isDisabled={status.signingOut}>
        <Switch.Content>
          <Label>自动刷新</Label>
          <Switch.Control><Switch.Thumb /></Switch.Control>
        </Switch.Content>
      </Switch>
      <Button variant="secondary" aria-label="刷新" onPress={status.refresh}
        isPending={status.refreshing} isDisabled={status.signingOut}>
        <Icon name="refresh" />
        <span>刷新</span>
      </Button>
    </div>
  );
}
