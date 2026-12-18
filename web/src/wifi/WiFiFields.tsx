import { Label, ListBox, Select, Switch } from "@heroui/react";
import type { WiFiInput, WiFiRadio } from "../api/wifi";
import { WiFiCredentials } from "./WiFiCredentials";
import { BandPicker } from "./BandPicker";
import { modes } from "./labels";

const switches = [
  ["enabled", "启用 WiFi"],
  ["internet", "允许访问公网"],
  ["lan", "允许与有线 LAN 互访"],
  ["admin", "允许访问管理页"],
] as const;

interface Props {
  radios: WiFiRadio[];
  draft: WiFiInput;
  busy: boolean;
  change: (patch: Partial<WiFiInput>) => void;
}

export function WiFiFields({ radios, draft, busy, change }: Props) {
  const radio = radios.find(item => item.id === draft.radio);
  const sixGHz = radio?.band === "6g";
  return (
    <>
      <WiFiCredentials draft={draft} busy={busy} change={change} sixGHz={sixGHz} />
      <BandPicker radios={radios} value={draft} busy={busy} enabled={draft.enabled !== false} onChange={choice => {
        const next = radios.find(r => r.id === choice.radio);
        change({ ...choice, encryption: next?.band === "6g" ? "sae" : draft.encryption });
      }} />
      <Select fullWidth isDisabled={busy || sixGHz} value={draft.encryption} onChange={id => {
        const next = modes.find(mode => mode.id === id);
        if (next) change({ encryption: next.id });
      }}>
        <Label>加密方式</Label>
        <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
        <Select.Popover>
          <ListBox>
            {modes.map(mode => (
              <ListBox.Item id={mode.id} key={mode.id} textValue={mode.name}>{mode.name}</ListBox.Item>
            ))}
          </ListBox>
        </Select.Popover>
      </Select>
      <div className="wifi-switches">
        {switches.map(([key, label]) => (
          <Switch key={key} isSelected={!!draft[key]} isDisabled={busy} onChange={value => change({ [key]: value })}>
            <Switch.Content>
              <Label>{label}</Label>
              <Switch.Control><Switch.Thumb /></Switch.Control>
            </Switch.Content>
          </Switch>
        ))}
      </div>
      <p className="text-sm text-muted">每个 WiFi 使用独立网段, 与其他 WiFi 隔离.</p>
    </>
  );
}
