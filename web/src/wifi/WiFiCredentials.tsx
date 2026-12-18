import { Button, Input, InputGroup, Label, TextField } from "@heroui/react";
import { useState } from "react";
import { canEditWiFiPassword, type WiFiInput, type WiFiNetwork } from "../api/wifi";
import { Icon } from "../components/Icon";

interface Props {
  draft: WiFiInput;
  busy: boolean;
  change: (patch: Partial<WiFiInput>) => void;
  network?: WiFiNetwork;
  sixGHz: boolean;
}

// 新增和编辑共用输入控件. 编辑时只显示本次输入的新密码.
export function WiFiCredentials({ draft, busy, change, network, sixGHz }: Props) {
  const [visible, setVisible] = useState(false);
  const open = network?.encryption === "none";
  const placeholder = !network ? "8 到 63 个 ASCII 字符" : open ? "留空保持开放" : "留空保留原密码";
  return (
    <>
      <TextField fullWidth autoFocus value={draft.ssid} isReadOnly={busy} onChange={ssid => change({ ssid })}>
        <Label>WiFi 名称 (SSID)</Label>
        <Input autoCapitalize="none" autoComplete="off" spellCheck="false" placeholder="最多 32 个 UTF-8 字节" />
      </TextField>
      {(!network || canEditWiFiPassword(network.encryption)) ? (
        <TextField fullWidth type={visible ? "text" : "password"} isReadOnly={busy} value={draft.password}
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
      ) : <p className="text-sm text-muted">此 WiFi 使用自定义认证, 密码请在 LuCI 中管理.</p>}
      {network && (
        <p className="text-sm text-muted">
          {open && `设置密码后将使用 ${sixGHz ? "WPA3" : "WPA2"} 加密. `}
          {network.secondary && "两个频段会同时更新. "}
          {network.disabled ? "保存后保持停用." : "修改后, 已连接的设备需要重新连接."}
        </p>
      )}
    </>
  );
}
