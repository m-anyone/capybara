import { Label, ListBox, Select } from "@heroui/react";
import type { WiFiNetwork, WiFiRadio } from "../api/wifi";
import { AccessChange } from "./AccessChange";
import { personalMode, type WiFiDraft } from "./actions";
import { BandPicker } from "./BandPicker";
import { isDualBandRadio } from "./bands";
import { bandName, encryptionName, modes } from "./labels";
import { WiFiName, WiFiPassword } from "./WiFiCredentials";

const createModes = [...modes, { id: "none", name: "开放 (无密码)" }] as const;

interface Props {
  radios: WiFiRadio[];
  draft: WiFiDraft;
  network?: WiFiNetwork;
  busy: boolean;
  change: (patch: Partial<WiFiDraft>) => void;
}

export function WiFiFields({ radios, draft, network, busy, change }: Props) {
  const sixGHz = radios.some(r => r.id === draft.radio && r.band === "6g");
  const choices = network ? radios.filter(isDualBandRadio) : radios;
  const canChangeBands = !network || (network.canChangeBands && choices.length > 1);
  const canChangeMode = !network || personalMode(network) || (network.encryption === "none" && draft.password);
  const options = network || sixGHz ? modes : createModes;
  return (
    <>
      <WiFiName draft={draft} busy={busy} change={change} />
      {canChangeBands ? (
        <BandPicker radios={choices} value={draft} busy={busy} enabled={draft.enabled !== false} onChange={choice => {
          const next = radios.find(r => r.id === choice.radio);
          change({ ...choice, encryption: next?.band === "6g" ? "sae" : draft.encryption });
        }} />
      ) : <p className="text-sm text-muted">频段 · {bandName(network, radios)}</p>}
      {canChangeMode ? (
        <Select fullWidth isDisabled={busy || sixGHz} value={draft.encryption} onChange={id => {
          const next = options.find(mode => mode.id === id);
          if (next) change(next.id === "none" ? { encryption: "none", password: "" } : { encryption: next.id });
        }}>
          <Label>加密方式</Label>
          <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
          <Select.Popover>
            <ListBox>
              {options.map(mode => <ListBox.Item key={mode.id} id={mode.id} textValue={mode.name}>{mode.name}</ListBox.Item>)}
            </ListBox>
          </Select.Popover>
        </Select>
      ) : <p className="text-sm text-muted">加密方式 · {encryptionName(network.encryption)}</p>}
      {draft.encryption !== "none" && <WiFiPassword draft={draft} network={network} busy={busy} change={change} />}
      <AccessChange draft={draft} network={network} busy={busy} change={change} />
      {!network && <p className="text-sm text-muted">各 WiFi 使用独立网段, 彼此隔离.</p>}
    </>
  );
}
