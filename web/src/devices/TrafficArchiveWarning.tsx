import { Alert } from "@heroui/react";
import { useCallback, useState } from "react";
import { archiveAction, archiveError, loadArchiveRepair, startArchiveRepair, type ArchiveIssue } from "../api/trafficArchive";
import { ServiceSetup } from "../components/ServiceSetup";
import type { SessionExpired } from "./useDeviceList";

interface Props {
  issue: ArchiveIssue;
  refresh: () => void;
  onChange: SessionExpired;
}

export function TrafficArchiveWarning({ issue, refresh, onChange }: Props) {
  const [changed, setChanged] = useState(false);
  const onReady = useCallback((state: "success" | "changed") => {
    setChanged(state === "changed");
    refresh();
  }, [refresh]);
  const action = archiveAction(issue.reason);
  const description = (changed ? "归档计划已变化, 请核对后重新确认. " : "") + archiveError(issue.reason)
    + (issue.retrying ? " 系统将自动重试, 间隔由 5 秒逐步增加至 60 秒." : "");
  return (
    <Alert status="warning" role="status" className="col-span-full gap-2 rounded-xl bg-warning-soft shadow-none">
      <Alert.Indicator />
      <Alert.Content className="min-w-0 flex-1 gap-1">
        <Alert.Title>流量归档计划异常</Alert.Title>
        {/* 错误和操作都绑定当前计划版本. 设备的定时采样可以独立刷新. */}
        <ServiceSetup key={issue.revision} action={action} description={description}
          progress={action === "重新检查" ? "正在检查归档计划" : "正在修复归档计划"}
          start={() => startArchiveRepair(issue.revision)} check={loadArchiveRepair}
          explain={archiveError} onReady={onReady} onChange={onChange} />
      </Alert.Content>
    </Alert>
  );
}
