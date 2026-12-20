import { Button, Card } from "@heroui/react";
import type { RecoveryTask } from "../api/recovery";
import { Icon } from "../components/Icon";
import { ServiceSetupButton } from "../components/ServiceSetup";
import type { useRecovery } from "./useRecovery";

const names = {
  import: "配置导入", wifi: "WiFi", timezone: "系统时区",
  limits: "设备限速", reboot: "重启计划", archive: "流量归档", update: "更新清理",
};
const steps = { hostname: "设备名", hosts: "自定义 host", timezone: "系统时区", reboot: "重启计划" };

function description({ id, state, steps: pending }: RecoveryTask) {
  if (state === "blocked" && id === "import") return "导入恢复记录校验失败. 请查看系统日志, 核对数据库后重新检查.";
  if (state === "blocked") return "配置可能经过手动修改, 或恢复记录已损坏. 请查看日志并核对配置后重新检查.";
  if (id === "update") return state === "running" ? "正在清理更新后的数据库快照和临时文件." : "更新后的数据库快照和临时文件仍待清理.";
  if (state === "running" && id !== "import") return "正在核对并恢复配置.";
  switch (id) {
    case "import": return pending?.length
      ? "上次导入中断, 需要还原" + pending.map(step => steps[step]).join(", ") + "."
      : "上次导入中断, 需要核对配置并清理恢复记录.";
    case "wifi": return "无线网络配置尚未完成, 请查看 WiFi 日志.";
    case "timezone": return "时区或定时任务服务仍待恢复.";
    case "limits": return "限速规则尚未确认生效.";
    case "reboot": return "重启计划的保护措施尚未确认生效.";
    case "archive": return "每日流量归档计划暂时无法启用, 可在设备详情查看原因.";
  }
}

export function RecoveryPanel({ recovery }: { recovery: ReturnType<typeof useRecovery> }) {
  const { tasks, loadError, reload, sending, retry, failure } = recovery;
  if (!tasks.length && !loadError) return null;
  return (
    <Card className="system-settings">
      <div className="flex flex-col gap-1 pt-4 pb-2">
        <Card.Title><Icon name="activity" />系统恢复</Card.Title>
        {tasks.some(task => task.state === "waiting") && (
          <p className="text-sm text-muted">系统会自动重试, 间隔从 5 秒逐步增加至 60 秒.</p>
        )}
      </div>
      {loadError && (
        <div className="flex flex-wrap items-center justify-between gap-3 py-3">
          <p className="text-sm text-danger" role="alert">{loadError}</p>
          <Button size="sm" variant="secondary" onPress={reload}>重新加载</Button>
        </div>
      )}
      {tasks.map(task => (
        <div key={task.id} className="system-row">
          <strong className="text-sm font-medium">{names[task.id]}</strong>
          <p className="flex flex-col gap-1 text-sm text-muted">
            {description(task)}
            {failure?.id === task.id && <span role="alert" className="text-danger">{failure.text}</span>}
          </p>
          <ServiceSetupButton size="sm" variant="secondary" isDisabled={!!sending || !!loadError}
            busy={task.state === "running" || sending === task.id} onPress={() => retry(task)}
            action={task.state === "blocked" ? "重新检查" : "立即重试"} />
        </div>
      ))}
    </Card>
  );
}
