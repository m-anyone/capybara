import { InputGroup, Label, TextField } from "@heroui/react";
import { parseMbps } from "../api/limits";
import type { WiFiDraft } from "./actions";

interface Props {
  draft: WiFiDraft;
  busy: boolean;
  change: (patch: Partial<WiFiDraft>) => void;
}

const fields = [["download", "下载限速"], ["upload", "上传限速"]] as const;

export function WiFiLimitFields({ draft, busy, change }: Props) {
  const limited = fields.some(([key]) => (parseMbps(draft[key] ?? "") ?? 0) > 0);
  return (
    <div className="grid gap-2 border-t border-separator pt-4">
      <div className="wifi-limit-fields">
        {fields.map(([key, label]) => (
          <TextField key={key} fullWidth isReadOnly={busy} value={draft[key] ?? ""}
            isInvalid={parseMbps(draft[key] ?? "") === null} onChange={value => change({ [key]: value })}>
            <Label>{label}</Label>
            <InputGroup fullWidth>
              <InputGroup.Input inputMode="decimal" placeholder="不限" autoComplete="off" />
              <InputGroup.Suffix>Mbps</InputGroup.Suffix>
            </InputGroup>
          </TextField>
        ))}
      </div>
      <p className="text-sm text-muted">此 WiFi 的所有设备和频段共用上限. 留空或填 0 表示不限速.</p>
      {limited && <p className="text-sm text-muted">开启流量分载时, 部分流量可能绕过限速.</p>}
    </div>
  );
}
