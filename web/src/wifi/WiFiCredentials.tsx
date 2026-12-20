import { Button, Input, InputGroup, Label, TextField } from "@heroui/react";
import { useState } from "react";
import { canEditWiFiPassword, type WiFiInput, type WiFiNetwork } from "../api/wifi";
import { Icon } from "../components/Icon";

interface Props {
  draft: WiFiInput;
  busy: boolean;
  change: (patch: Partial<WiFiInput>) => void;
  network?: WiFiNetwork;
}

export function WiFiName({ draft, busy, change }: Props) {
  return (
    <TextField fullWidth autoFocus value={draft.ssid} isReadOnly={busy} onChange={ssid => change({ ssid })}>
      <Label>WiFi 名称 (SSID)</Label>
      <Input autoCapitalize="none" autoComplete="off" spellCheck="false" placeholder="最多 32 个 UTF-8 字节" />
    </TextField>
  );
}

// 编辑时只显示本次输入的新密码. 切换至开放模式后卸载字段, 再次输入时默认隐藏.
export function WiFiPassword({ draft, busy, change, network }: Props) {
  const [visible, setVisible] = useState(false);
  if (network && !canEditWiFiPassword(network.encryption)) {
    return <p className="text-sm text-muted">此 WiFi 使用自定义认证, 密码请在 LuCI 中管理.</p>;
  }
  const open = network?.encryption === "none";
  const placeholder = !network ? "8 到 63 个 ASCII 字符" : open ? "留空保持开放" : "留空保留原密码";
  return (
    <TextField fullWidth type={visible ? "text" : "password"} isReadOnly={busy} value={draft.password ?? ""}
      autoComplete="new-password" onChange={password => change({ password })}>
      <Label>{network ? "新密码" : "WiFi 密码"}</Label>
      <InputGroup fullWidth>
        <InputGroup.Input autoCapitalize="none" spellCheck="false" placeholder={placeholder} />
        <InputGroup.Suffix>
          <Button type="button" size="sm" variant="ghost" isIconOnly aria-label={visible ? "隐藏密码" : "显示密码"}
            onPress={() => setVisible(!visible)}>
            <Icon name={visible ? "eyeOff" : "eye"} />
          </Button>
        </InputGroup.Suffix>
      </InputGroup>
    </TextField>
  );
}
