import { Button, Card, Spinner } from "@heroui/react";
import { useRef, useState } from "react";
import { exportConfig, exportOpenWrt, previewConfig, previewOpenWrt } from "../api/config";
import { message } from "../api/session";
import { Icon } from "../components/Icon";
import { ImportDialog, type Selection } from "./ImportDialog";

interface Props {
  onChange: (session: null) => void;
  native: boolean;
}

function saveFile(data: Blob, native: boolean) {
  const link = document.createElement("a");
  const date = new Date().toLocaleDateString("sv-SE");
  link.download = native ? `openwrt-${date}.tar.gz` : `capybara-${date}.json`;
  link.href = URL.createObjectURL(data);
  link.click();
  // 浏览器在下一轮事件循环中开始读取下载内容.
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}

export function ConfigTransfer({ native, onChange }: Props) {
  const picker = useRef<HTMLInputElement>(null);
  const [selection, setSelection] = useState<Selection>();
  const [busy, setBusy] = useState<"download" | "preview">();
  const [error, setError] = useState("");
  const title = native ? "OpenWrt 配置" : "卡皮巴拉配置";

  async function transfer(file?: File) {
    if (busy) return;
    setError("");
    setBusy(file ? "preview" : "download");
    try {
      if (file) {
        const summary = await (native ? previewOpenWrt(file) : previewConfig(file));
        if (!summary) return onChange(null);
        setSelection({ file, summary });
      } else {
        const blob = await (native ? exportOpenWrt() : exportConfig());
        if (!blob) return onChange(null);
        saveFile(blob, native);
      }
    } catch (cause) {
      setError(message(cause));
    } finally {
      setBusy(undefined);
    }
  }

  return (
    <Card className="config-transfer">
      <Card.Title><Icon name="archive" />{title}</Card.Title>
      <div className="transfer-row">
        <div>
          <p className="text-muted">{native
            ? "网络, WiFi, 账号和 SSH 密钥等. 仅限同机型和兼容固件."
            : "运行端口, 设备名, 时区, 自定义 host, 设备备注, 重启计划和会话设置. 支持跨机型迁移."}</p>
          {error && <p className="text-danger">{error}</p>}
        </div>
        <div className="transfer-actions">
          <Button size="sm" variant="secondary" isPending={busy === "download"} isDisabled={!!busy}
            onPress={() => transfer()}>
            {busy === "download" ? <Spinner size="sm" color="current" /> : <Icon name="download" />}导出
          </Button>
          <Button size="sm" variant="secondary" isPending={busy === "preview"} isDisabled={!!busy}
            onPress={() => picker.current?.click()}>
            {busy === "preview" ? <Spinner size="sm" color="current" /> : <Icon name="upload" />}导入
          </Button>
          <input type="file" hidden ref={picker} accept={native ? ".tar.gz,.tgz,application/gzip" : ".json,application/json"}
            onChange={event => {
              const file = event.target.files?.[0];
              event.target.value = "";
              if (file) void transfer(file);
            }} />
        </div>
      </div>
      {selection && <ImportDialog selection={selection} onChange={onChange} onClose={() => setSelection(undefined)} />}
    </Card>
  );
}
