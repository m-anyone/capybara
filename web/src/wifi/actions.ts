import {
  prepareWiFiUpdate, type WiFiConfig, type WiFiInput, type WiFiNetwork, type WiFiUpdate,
} from "../api/wifi.ts";
import { bandIDs } from "./bands.ts";
import { modes } from "./labels.ts";

export type WiFiAction = { kind: "add" } | { kind: "edit"; network: WiFiNetwork };
export type WiFiDraft = WiFiInput & { isolate?: boolean };

export function personalMode(network: WiFiNetwork) {
  const name = network.encryption.split("+", 1)[0];
  return modes.find(mode => mode.id === name)?.id;
}

// 共享网段的迁移单独选择. 迁移时沿用公网设置, LAN 和管理页默认关闭.
export function editDraft(network: WiFiNetwork, config: WiFiConfig): WiFiDraft {
  const sixGHz = config.radios.some(r => r.id === network.radio && r.band === "6g");
  return {
    ssid: network.ssid, password: "", radio: network.radio, secondary: network.secondary,
    encryption: personalMode(network) ?? (sixGHz ? "sae" : "psk2"),
    enabled: !network.disabled, internet: network.internet,
    lan: !!network.gateway && !!network.lan, admin: !!network.gateway && !!network.admin,
  };
}

export function editChanges(network: WiFiNetwork, draft: WiFiDraft, config: WiFiConfig) {
  // 空密码保留开放网络或原认证. 自定义认证沿用原配置.
  if (draft.encryption === "none") return "请选择加密方式";
  const chooseMode = personalMode(network) || (network.encryption === "none" && draft.password);
  return prepareWiFiUpdate(network, {
    newSSID: draft.ssid, password: draft.password, enabled: draft.enabled,
    encryption: chooseMode ? draft.encryption : undefined,
    radios: network.canChangeBands ? bandIDs(draft) : undefined,
    access: network.canToggle && (network.gateway || draft.isolate)
      ? { internet: draft.internet, lan: !!draft.lan, admin: !!draft.admin } : undefined,
  }, config);
}

// 多项修改共用一条连接提示, 优先说明需要提前切换管理入口的操作.
export function connectionRisk(network: WiFiNetwork, update: WiFiUpdate | "delete") {
  if (network.disabled) return null;
  if (update === "delete" || update.enabled === false ||
    (update.access && (!network.gateway || (network.admin && !update.access.admin)))) return "switch";
  if (update.newSSID || update.password || update.encryption || update.radios) return "reconnect";
  return null;
}
