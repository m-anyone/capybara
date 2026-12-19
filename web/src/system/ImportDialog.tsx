import { Button, Input, Label, Modal, Spinner, TextField } from "@heroui/react";
import { useState } from "react";
import { importConfig, importOpenWrt, type ConfigPreview, type NativePreview } from "../api/config";
import { message, SessionError } from "../api/session";
import { weekdays } from "../reboot/plan";
import { PortResult } from "../settings/PortResult";

export interface Selection {
  file: File;
  summary: ConfigPreview | NativePreview;
}

interface Props {
  selection: Selection;
  onClose: () => void;
  onChange: (session: null) => void;
}

function lifetime(seconds: number) {
  if (seconds % 86400 === 0) return `${seconds / 86400} 天`;
  if (seconds % 3600 === 0) return `${seconds / 3600} 小时`;
  if (seconds % 60 === 0) return `${seconds / 60} 分钟`;
  return `${seconds} 秒`;
}

function Summary({ summary }: Pick<Selection, "summary">) {
  if ("files" in summary) return (
    <dl className="transfer-summary">
      <dt>设备型号</dt><dd>{summary.model}</dd>
      <dt>设备标识</dt><dd>{summary.board}</dd>
      <dt>目标平台</dt><dd>{summary.target}</dd>
      <dt>固件版本</dt><dd>OpenWrt {summary.version}</dd>
      <dt>配置文件</dt><dd>{summary.files} 个</dd>
    </dl>
  );
  const plan = summary.rebootPlan;
  const days = plan.days.length === 7 ? "每天" : plan.days.map(day => weekdays[day - 1]).join(", ");
  return (
    <dl className="transfer-summary">
      <dt>运行端口</dt><dd>{summary.port ?? "保留当前端口"}</dd>
      <dt>设备名</dt><dd>{summary.hostname}</dd>
      <dt>系统时区</dt><dd>{summary.timezone}</dd>
      <dt>自定义 host</dt><dd>{summary.hosts} 条</dd>
      <dt>设备备注</dt><dd>{summary.deviceNotes} 条</dd>
      <dt>重启计划</dt><dd>{plan.enabled ? "启用" : "关闭"} · {days} {plan.time}</dd>
      <dt>会话设置</dt><dd>{lifetime(summary.sessionTTLSeconds)} · 最多 {summary.maxSessions} 个</dd>
    </dl>
  );
}

export function ImportDialog({ selection: { file, summary }, onClose, onChange }: Props) {
  const native = "files" in summary;
  const [confirmation, setConfirmation] = useState("");
  const [phase, setPhase] = useState<"ready" | "saving" | "done" | "check">("ready");
  const [error, setError] = useState("");
  const [port, setPort] = useState<number>();
  const saving = phase === "saving";
  const finished = phase === "done" || phase === "check";
  const disabled = native && confirmation !== "恢复";

  async function apply() {
    if (phase !== "ready" || disabled) return;
    setPhase("saving");
    setError("");
    try {
      // 确认后才提交同一份已预览的文件. 结果不确定时先检查设备, 避免重复覆盖.
      const ok = await (native ? importOpenWrt(file) : importConfig(file));
      if (!ok) return onChange(null);
      if (typeof ok === "number") setPort(ok);
      setPhase("done");
    } catch (cause) {
      const known = cause instanceof SessionError && cause.status !== 0;
      if (!known && !native && summary.port) {
        setPort(summary.port);
        setPhase("check");
        return;
      }
      setError(known ? message(cause) : "连接已中断, 请检查路由器的配置和管理地址.");
      setPhase(known && cause.status !== 500 ? "ready" : "check");
    }
  }

  const title = native ? "恢复 OpenWrt 配置" : "导入卡皮巴拉配置";
  return (
    <Modal.Backdrop isOpen isDismissable={!saving && !finished} isKeyboardDismissDisabled={saving || finished}
      onOpenChange={open => { if (!open && !saving && !finished) onClose(); }}>
      <Modal.Container placement="center" size="md">
        <Modal.Dialog>
          <Modal.Header><Modal.Heading>{phase === "done" ? "配置已恢复" : title}</Modal.Heading></Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            {port ? <PortResult port={port} uncertain={phase === "check"} /> : phase === "done" ? <p>{native
              ? "请手动重启路由器使配置生效, 然后使用备份中的管理地址和 root 密码登录."
              : "卡皮巴拉配置已应用. 点击完成刷新页面."}</p> : !finished && (
              <>
                <p className="text-muted text-sm wrap-anywhere">{file.name}</p>
                <Summary summary={summary} />
                {native ? (
                  <>
                    <p className="text-sm text-danger">仅恢复可信备份. 这会覆盖网络, WiFi, 账号和 SSH 密钥等配置, 管理地址和密码可能改变. 请先备份当前设备.</p>
                    <TextField fullWidth value={confirmation} onChange={setConfirmation} isReadOnly={saving}>
                      <Label>输入 "恢复" 确认操作</Label>
                      <Input autoComplete="off" spellCheck="false" />
                    </TextField>
                  </>
                ) : <p className="text-sm">将替换以上设置, 包括所有自定义 host 和离线设备的备注. 当前登录会话保留在本机.
                  {summary.port && " 运行端口变更后请使用新端口访问."}</p>}
              </>
            )}
            {error && <p className="text-sm text-danger">{error}</p>}
          </Modal.Body>
          <Modal.Footer>
            {finished ? <Button onPress={() => location.reload()}>{port ? "刷新原页面" : "完成"}</Button> : (
              <>
                <Button variant="secondary" isDisabled={saving} onPress={onClose}>取消</Button>
                <Button variant={native ? "danger" : "primary"} isDisabled={disabled} isPending={saving} onPress={apply}>
                  {saving && <Spinner size="sm" color="current" />}{native ? "确认恢复" : "确认导入"}
                </Button>
              </>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
