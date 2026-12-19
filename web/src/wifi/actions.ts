import { wiFiBandError, wiFiEditError, wiFiError, type WiFiAPI, type WiFiConfig, type WiFiInput, type WiFiNetwork } from "../api/wifi.ts";
import { nextAccess, type Access } from "./access.ts";
import { bandIDs } from "./bands.ts";

export type WiFiAction =
  | { kind: "add" }
  | { kind: "power"; network: WiFiNetwork; enabled: boolean }
  | { kind: "bands" | "edit" | "delete" | Access; network: WiFiNetwork };

// 连接数无法判断当前浏览器的接入方式. 根据操作区分可尝试重连和需要提前切换管理入口的情况.
export function connectionRisk(action: WiFiAction) {
  if (action.kind === "add" || action.network.disabled) return null;
  switch (action.kind) {
    case "edit":
    case "bands": return "reconnect";
    case "delete":
    case "isolate": return "switch";
    case "power": return action.enabled ? null : "switch";
    case "admin": return action.network.admin ? "switch" : null;
    default: return null;
  }
}

export function validateDraft(action: WiFiAction, draft: WiFiInput, config: WiFiConfig) {
  switch (action.kind) {
    case "add": return { invalid: wiFiError(draft, config), unchanged: false };
    case "edit": return {
      invalid: wiFiEditError(action.network, draft.ssid, draft.password, config),
      unchanged: draft.ssid === action.network.ssid && !draft.password,
    };
    case "bands": {
      const ids = bandIDs(draft);
      const original = bandIDs(action.network);
      return {
        invalid: wiFiBandError(ids, config, action.network.ssid, action.network.id),
        unchanged: ids.length === original.length && original.every(id => ids.includes(id)),
      };
    }
    default: return { invalid: "", unchanged: false };
  }
}

// 确认文案和提交使用同一目标状态. 启停请求只带热点标识及启用状态.
export function dialogAction(action: WiFiAction, api: WiFiAPI, draft: WiFiInput) {
  switch (action.kind) {
    case "add": return {
      title: "添加 WiFi", button: draft.enabled === false ? "保存" : "保存并应用",
      submit: () => api.addWiFi(draft),
    };
    case "edit": return {
      title: "编辑 WiFi", button: action.network.disabled ? "保存" : "保存并应用",
      submit: () => api.editWiFi(action.network, draft.ssid, draft.password),
    };
    case "bands": return {
      title: "编辑频段", button: "保存并应用",
      submit: () => api.setWiFiBands(action.network, bandIDs(draft)),
    };
    case "delete": return {
      title: "删除 WiFi", button: "确认删除",
      submit: () => api.deleteWiFi(action.network),
    };
    case "power": return {
      title: action.enabled ? "启用 WiFi" : "停用 WiFi",
      button: action.enabled ? "确认启用" : "确认停用",
      submit: () => api.setWiFiEnabled(action.network, action.enabled),
    };
    default: {
      const { title, button, internet, lan, admin } = nextAccess(action.network, action.kind);
      return { title, button, submit: () => api.setWiFiAccess(action.network, internet, lan, admin) };
    }
  }
}
