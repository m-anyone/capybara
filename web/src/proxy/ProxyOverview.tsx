import { Button, Card, Chip, Label, Switch } from "@heroui/react";
import { useRef, useState } from "react";
import type { ProxyChange } from "../api/proxy";
import { Icon } from "../components/Icon";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { capacity } from "../format";
import { Editor } from "./Editor";
import { isKernelInstall, KernelProgress } from "./KernelProgress";
import { inventory } from "./model";
import type { ProxyPanel } from "./useProxy";

const confirmActions = {
  stop: ["停用代理", "停用后, 已设置代理的设备将使用直连."],
  rollback: ["回退内核", "切换到保留的上一版本, 期间代理连接可能短暂中断."],
  uninstall: ["卸载内核", "卸载 Mihomo 并停用代理, 已设置代理的设备将使用直连."],
  upload: ["安装本地文件", "上传并校验安装包后, 将安装并启用 Mihomo."],
};

export function ProxyOverview({ panel }: { panel: ProxyPanel }) {
  const { state, busy, save, clearError } = panel;
  const { service, task, subscriptions, groups, devices } = state;
  const { revision, installed, running, enabled, recommended, downloadUrl, version } = service;
  const file = useRef<HTMLInputElement>(null);
  const [confirm, setConfirm] = useState<{ action: keyof typeof confirmActions; command: ProxyChange }>();
  function ask(action: "uninstall" | "rollback" | "stop") {
    clearError();
    setConfirm({ action, command: { action, revision } });
  }
  const setup = !installed ? "安装并启用" : version !== recommended ? "更新并启用" : service.reason ? "重新安装并启用" : "";
  const retry = task.state === "failed" && task.action === "install";
  const installing = task.state === "running" && isKernelInstall(task);
  const serviceStatus = running ? "运行中" : !installed ? "未安装" : enabled ? "启动异常" : "已停用";
  const installStatus = installed && version !== recommended ? "更新中" : "安装中";
  const empty = groups.filter(inventory(state).empty);
  const errors = subscriptions.filter(sub => sub.error);

  return (
    <>
      <Card className="proxy-card">
        <div className="proxy-line justify-between">
          <Card.Title><Icon name="exchange" />代理服务
            <Chip size="sm" variant="soft" color={installing ? "accent" : running ? "success" : "default"}>
              {installing ? installStatus : serviceStatus}
            </Chip>
          </Card.Title>
          {installed && (
            <Switch isSelected={enabled} isDisabled={busy}
              onChange={value => value ? void save({ action: "start", revision }) : ask("stop")}>
              <Switch.Content><Label>启用代理</Label><Switch.Control><Switch.Thumb /></Switch.Control></Switch.Content>
            </Switch>
          )}
        </div>
        <dl className="proxy-stats">
          <div><dt>配置设备</dt><dd>{devices.length} 台</dd></div>
          <div><dt>下载速率</dt><dd>{running ? capacity(service.download) + "/s" : "—"}</dd></div>
          <div><dt>上传速率</dt><dd>{running ? capacity(service.upload) + "/s" : "—"}</dd></div>
        </dl>
        {!installing && service.reason && <p className="text-danger">{service.reason}</p>}
        {!installing && installed && (service.reason || (enabled && !running)) && (
          <ServiceSetupButton variant="secondary" size="sm" action="修复并启动" busy={busy && task.action === "repair"}
            isDisabled={busy} onPress={() => save({ action: "repair", revision })} />
        )}
        {!!empty.length && <p className="text-danger">以下分组为空, 关联设备使用直连. <a href="#proxy-groups">
          {empty.map(group => group.name).join(", ")}</a></p>}
        {!!errors.length && <a href="#proxy-subscriptions">{errors.length} 个订阅更新异常, 查看订阅</a>}
        {!!state.rules.error && <a href="#proxy-rules">分流规则更新异常, 查看分流规则</a>}
        <p className="text-muted">默认直连. 在<a href="#devices">设备管理</a>中点击设备, 在详情中选择代理模式和出口.</p>
      </Card>
      <Card className="proxy-card">
        <div className="proxy-line justify-between">
          <Card.Title><Icon name="router" />Mihomo 内核</Card.Title>
          {installed && <span>当前版本 {version}</span>}
        </div>
        {installing && <KernelProgress task={task} service={service} />}
        {task.state === "failed" && isKernelInstall(task) && (
          <p role="alert" className="rounded-xl bg-danger-soft p-3 text-danger">{task.reason || "内核安装失败, 请重试"}</p>
        )}
        <div className="proxy-line justify-between">
          <p>推荐版本 {recommended}{!installing && service.size > 0 && " · " + capacity(service.size)}</p>
          <div className="proxy-line">
            {setup && <ServiceSetupButton action={retry ? "重试安装" : setup} isDisabled={busy} busy={busy && task.action === "install"}
              onPress={() => save({ action: "install", revision })} />}
            <Button variant="secondary" isDisabled={busy} onPress={() => file.current?.click()}>
              <Icon name="upload" />手动上传
            </Button>
            <input type="file" ref={file} hidden accept=".gz" aria-label="Mihomo 安装包" onChange={event => {
              const selected = event.target.files?.[0];
              event.target.value = "";
              if (!selected) return;
              clearError();
              setConfirm({ action: "upload", command: { action: "upload", revision, file: selected } });
            }} />
          </div>
        </div>
        {!installing && downloadUrl && <p className="text-muted">可先从 GitHub 下载到本机, 再上传原始压缩包.{" "}
          <a href={downloadUrl} target="_blank" rel="noreferrer">下载 {downloadUrl.split("/").at(-1)}</a></p>}
        {installed && (
          <div className="proxy-line border-t border-separator pt-3">
            {service.rollback && <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => ask("rollback")}>回退内核</Button>}
            <Button size="sm" variant="ghost" className="text-danger" isDisabled={busy} onPress={() => ask("uninstall")}>卸载内核</Button>
          </div>
        )}
      </Card>
      {confirm && (
        <Editor panel={panel} command={confirm.command} close={() => setConfirm(undefined)}
          title={confirmActions[confirm.action][0]} action="确认" danger={confirm.action === "uninstall"}>
          {confirm.command.action === "upload" && <p>{confirm.command.file.name} · {capacity(confirm.command.file.size)}</p>}
          <p>{confirmActions[confirm.action][1]}</p>
        </Editor>
      )}
    </>
  );
}
