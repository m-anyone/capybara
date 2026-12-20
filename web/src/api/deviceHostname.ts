import { validMAC } from "./devices.ts";
import { isRevision } from "./revision.ts";
import { logRequestId, readJSON, request, responseError, saveSystemSetting, SessionError, validHostname } from "./session.ts";

export interface DeviceHostname {
  mac: string;
  hostname: string;
  revision: string;
}

const endpoint = "/api/session/device-hostname";

export function deviceHostnameError(name: string): string {
  if (name === "") return "";
  if (typeof name !== "string" || !validHostname(name)) {
    return "请使用 1-63 个英文字母, 数字或连字符 (-), 首尾使用字母或数字";
  }
  // dnsmasq 会把这些名称解析成租期或控制指令.
  if (/^(?:ignore|infinite|[0-9]+[smhdw]?)$/i.test(name)) {
    return "此名称会被 DHCP 识别为租期或指令, 请换一个名称";
  }
  return "";
}

export class DeviceHostnameChanged extends SessionError {
  readonly current: DeviceHostname;

  constructor(response: Response, current: DeviceHostname) {
    super(412, "deviceHostname", logRequestId(response));
    this.current = current;
  }
}

async function readHostname(response: Response, mac: string, expected?: string): Promise<DeviceHostname | null> {
  if (response.status === 401) return null;
  if (response.status !== 200 && !(response.status === 412 && expected !== undefined)) {
    throw responseError(response, "deviceHostname");
  }
  // 已有租约可能带域名后缀. 读回原值供核对, 仅对新名称应用单个标签的限制.
  const data = await readJSON<DeviceHostname>(response, "deviceHostname");
  if (!validMAC(data?.mac) || data.mac.toLowerCase() !== mac || !isRevision(data.revision)
    || typeof data.hostname !== "string" || /[\p{Cc}\p{Cs}]/u.test(data.hostname)
    || new TextEncoder().encode(data.hostname).length > 253) {
    throw responseError(response, "deviceHostname", 0);
  }
  const state = { mac, hostname: data.hostname, revision: data.revision };
  if (response.status === 412) throw new DeviceHostnameChanged(response, state);
  if (expected !== undefined && data.hostname !== expected) throw responseError(response, "deviceHostname", 0);
  return state;
}

export async function loadDeviceHostname(mac: string, signal?: AbortSignal) {
  if (!validMAC(mac)) throw new SessionError(400, "deviceHostname");
  mac = mac.toLowerCase();
  return readHostname(await request(`${endpoint}?mac=${encodeURIComponent(mac)}`, "GET", undefined, signal), mac);
}

export async function saveDeviceHostname({ mac, hostname, revision }: DeviceHostname) {
  if (!validMAC(mac) || deviceHostnameError(hostname) || !isRevision(revision)) throw new SessionError(400, "deviceHostname");
  mac = mac.toLowerCase();
  return readHostname(await saveSystemSetting(endpoint, { mac, hostname, revision }), mac, hostname);
}
