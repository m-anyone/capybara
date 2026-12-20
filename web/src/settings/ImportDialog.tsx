import { Button, Modal, Spinner } from "@heroui/react";
import { useState } from "react";
import { importConfig, previewConfig, type ConfigPreview } from "../api/config";
import { message, SessionError } from "../api/session";
import { weekdays } from "../reboot/plan";
import { PortResult } from "./PortResult";

export interface Selection {
  file: File;
  summary: ConfigPreview;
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

export function ImportDialog({ selection: { file, summary: initial }, onClose, onChange }: Props) {
  const [summary, setSummary] = useState(initial);
  const [phase, setPhase] = useState<"ready" | "saving" | "done" | "check" | "stale" | "preview">("ready");
  const [error, setError] = useState("");
  const [port, setPort] = useState<number>();
  const saving = phase === "saving" || phase === "preview";
  const finished = phase === "done" || phase === "check";

  // 冲突后只允许重新预览同一文件. 重新确认时使用新版本, 失败时保持旧提交失效.
  async function reload() {
    if (phase !== "stale") return;
    setPhase("preview");
    setError("");
    try {
      const current = await previewConfig(file);
      if (!current) return onChange(null);
      setSummary(current);
      setPhase("ready");
    } catch (cause) {
      setError(message(cause));
      setPhase("stale");
    }
  }

  async function apply() {
    if (phase !== "ready") return;
    setPhase("saving");
    setError("");
    try {
      // 确认后才提交同一份已预览的文件. 结果不确定时先检查设备, 避免重复覆盖.
      const ok = await importConfig(file, summary.revision);
      if (!ok) return onChange(null);
      if (typeof ok === "number") setPort(ok);
      setPhase("done");
    } catch (cause) {
      const known = cause instanceof SessionError && cause.status !== 0;
      if (!known && summary.port) {
        setPort(summary.port);
        setPhase("check");
        return;
      }
      setError(known ? message(cause) : "连接已中断, 请检查路由器的配置和管理地址.");
      if (known && cause.status === 412) return setPhase("stale");
      setPhase(known && cause.status !== 500 ? "ready" : "check");
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!saving && !finished} isKeyboardDismissDisabled={saving || finished}
      onOpenChange={open => { if (!open && !saving && !finished) onClose(); }}>
      <Modal.Container placement="center" size="md">
        <Modal.Dialog>
          <Modal.Header><Modal.Heading>{phase === "done" ? "配置已导入" : "导入卡皮巴拉配置"}</Modal.Heading></Modal.Header>
          <Modal.Body className="flex flex-col gap-4">
            {port && <PortResult port={port} uncertain={phase === "check"} />}
            {!port && phase === "done" && <p>卡皮巴拉配置已应用. 点击完成刷新页面.</p>}
            {!finished && (
              <>
                <p className="text-muted text-sm wrap-anywhere">{file.name}</p>
                <Summary summary={summary} />
                <p className="text-sm">将替换以上设置, 包括所有自定义 host 和离线设备的备注. 当前登录会话保留在本机.
                  {summary.port && " 运行端口变更后请使用新端口访问."}</p>
              </>
            )}
            {error && <p role="alert" className="text-sm text-danger">{error}</p>}
          </Modal.Body>
          <Modal.Footer>
            {finished ? <Button onPress={() => location.reload()}>{port ? "刷新原页面" : "完成"}</Button> : (
              <>
                <Button variant="secondary" isDisabled={saving} onPress={onClose}>取消</Button>
                {phase === "stale" || phase === "preview" ? (
                  <Button isPending={saving} onPress={reload}>重新预览</Button>
                ) : (
                  <Button isPending={saving} onPress={apply}>
                    {saving && <Spinner size="sm" color="current" />}确认导入
                  </Button>
                )}
              </>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
