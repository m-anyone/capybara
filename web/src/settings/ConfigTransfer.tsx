import { Button, Card, Spinner } from "@heroui/react";
import { useRef, useState } from "react";
import { exportConfig, previewConfig } from "../api/config";
import { message, SessionError } from "../api/session";
import { Icon } from "../components/Icon";
import { ImportDialog, type Selection } from "./ImportDialog";

function saveFile(data: Blob) {
  const link = document.createElement("a");
  const date = new Date().toLocaleDateString("sv-SE");
  link.download = `capybara-${date}.json`;
  link.href = URL.createObjectURL(data);
  link.click();
  // 浏览器在下一轮事件循环中开始读取下载内容.
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}

interface Props {
  onChange: (session: null) => void;
  pending: string;
  onPending: (cause: SessionError) => void;
}

export function ConfigTransfer({ onChange, pending, onPending }: Props) {
  const picker = useRef<HTMLInputElement>(null);
  const [selection, setSelection] = useState<Selection>();
  const [retryFile, setRetryFile] = useState<File>();
  const [busy, setBusy] = useState<"download" | "preview">();
  const [error, setError] = useState("");
  const [interruptedExport, setInterruptedExport] = useState(false);

  // 导入中断会使原预览失效. 保留本地文件, 恢复后由用户重新预览并确认.
  function pause(file?: File, cause?: SessionError) {
    setSelection(undefined);
    if (file) setRetryFile(file);
    setInterruptedExport(!file);
    setError("");
    if (cause) onPending(cause);
  }

  async function transfer(file?: File) {
    if (busy || pending) return;
    if (file && file !== retryFile) setRetryFile(undefined);
    setInterruptedExport(false);
    setError("");
    setBusy(file ? "preview" : "download");
    try {
      if (file) {
        const summary = await previewConfig(file);
        if (!summary) return onChange(null);
        setRetryFile(undefined);
        setSelection({ file, summary });
      } else {
        const blob = await exportConfig();
        if (!blob) return onChange(null);
        saveFile(blob);
      }
    } catch (cause) {
      if (cause instanceof SessionError && cause.action === "pendingImport") return pause(file, cause);
      setError(message(cause));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <Card className="config-transfer">
      <Card.Title><Icon name="archive" />卡皮巴拉配置</Card.Title>
      <div className="transfer-row">
        <div>
          <p className="text-muted">运行端口, 设备名, 时区, 自定义 host, 设备备注, 重启计划和会话闲置超时. 支持跨机型迁移.</p>
          {pending ? <p role="status">{pending}</p> : error && <p className="text-danger">{error}</p>}
          {!pending && interruptedExport && <p role="status">上次导出因配置恢复中断, 请重新导出.</p>}
        </div>
        <div className="transfer-actions">
          <Button size="sm" variant="secondary" isPending={busy === "download"} isDisabled={!!busy || !!pending}
            onPress={() => transfer()}>
            {busy === "download" ? <Spinner size="sm" color="current" /> : <Icon name="download" />}导出
          </Button>
          <Button size="sm" variant="secondary" isPending={busy === "preview" && !retryFile} isDisabled={!!busy || !!pending}
            onPress={() => picker.current?.click()}>
            {busy === "preview" && !retryFile ? <Spinner size="sm" color="current" /> : <Icon name="upload" />}导入
          </Button>
          <input type="file" hidden ref={picker} accept=".json,application/json"
            onChange={event => {
              const file = event.target.files?.[0];
              event.target.value = "";
              if (file) void transfer(file);
            }} />
        </div>
      </div>
      {retryFile && (
        <div className="transfer-row border-t border-separator">
          <p className="wrap-anywhere">{retryFile.name}</p>
          <div className="transfer-actions">
            <Button size="sm" variant="tertiary" isDisabled={!!busy} onPress={() => setRetryFile(undefined)}>取消</Button>
            <Button size="sm" isPending={busy === "preview"} isDisabled={!!busy || !!pending}
              onPress={() => transfer(retryFile)}>重新预览</Button>
          </div>
        </div>
      )}
      {selection && <ImportDialog selection={selection} onChange={onChange} onClose={() => setSelection(undefined)}
        pending={!!pending} onPending={cause => pause(selection.file, cause)} />}
    </Card>
  );
}
