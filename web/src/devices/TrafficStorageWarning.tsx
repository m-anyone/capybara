import { Alert } from "@heroui/react";
import type { TrafficStorage } from "../api/traffic";
import { capacity } from "../format";

export function TrafficStorageWarning({ overdueDays, lowSpaceBytes }: TrafficStorage) {
  return (
    <Alert status="warning" role="status" className="col-span-full gap-2 rounded-xl bg-warning-soft shadow-none">
      <Alert.Indicator />
      <Alert.Content className="gap-1 tabular-nums">
        <Alert.Title>流量存储提醒</Alert.Title>
        {lowSpaceBytes !== undefined && (
          <Alert.Description className="text-foreground">
            流量数据所在分区仅剩 <span className="whitespace-nowrap">{capacity(lowSpaceBytes, Math.floor)}</span>, 请释放空间.
          </Alert.Description>
        )}
        {overdueDays !== undefined && (
          <Alert.Description className="text-foreground">
            有 {overdueDays} 天的流量明细待归档, 请查看日志并检查 cron 归档任务.
          </Alert.Description>
        )}
      </Alert.Content>
    </Alert>
  );
}
