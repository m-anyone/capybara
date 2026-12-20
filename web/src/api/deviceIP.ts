import { validMAC } from "./devices.ts";
import { validIPv4, validUnicastIPv4 } from "./ipv4.ts";
import { isRevision } from "./revision.ts";
import { logRequestId, readJSON, request, responseError, saveSystemSetting, SessionError } from "./session.ts";

export interface DeviceIPUpdate {
  mac: string;
  ip: string;
  revision: string;
}

interface Subnet {
  cidr: string;
  gateway: string;
}

export interface DeviceIP extends DeviceIPUpdate {
  subnets: Subnet[];
}

const endpoint = "/api/session/device-ip";

// 使用数值计算实际的网络和广播地址, 支持跨八位组的子网以及高位为 1 的 IPv4.
function ipv4Number(ip: string) {
  return ip.split(".").reduce((value, octet) => value * 256 + Number(octet), 0);
}

function bounds(subnet: Subnet) {
  if (typeof subnet?.cidr !== "string" || !validUnicastIPv4(subnet.gateway)) return null;
  const [address, bits, extra] = subnet.cidr.split("/");
  if (extra !== undefined || !validIPv4(address) || !/^(?:[1-9]|[12]\d|30)$/.test(bits)) return null;
  const size = 2 ** (32 - Number(bits));
  const start = ipv4Number(address), end = start + size - 1, gateway = ipv4Number(subnet.gateway);
  if (start % size || gateway <= start || gateway >= end) return null;
  return { start, end };
}

export function deviceIPError(ip: string, subnets: Subnet[]): string {
  if (ip === "") return "";
  if (!validUnicastIPv4(ip)) return "请输入有效的 IPv4 单播地址";
  if (subnets.some(s => s.gateway === ip)) return "此地址是路由器网关, 请换一个地址";
  const value = ipv4Number(ip);
  let allowed = false;
  for (const subnet of subnets) {
    const range = bounds(subnet);
    if (!range || value < range.start || value > range.end) continue;
    if (value === range.start || value === range.end) return "此地址是网络地址或广播地址, 请换一个地址";
    allowed = true;
  }
  return allowed ? "" : "请使用下方可用网段内的地址";
}

export class DeviceIPChanged extends SessionError {
  readonly current: DeviceIP;

  constructor(response: Response, current: DeviceIP) {
    super(412, "deviceIP", logRequestId(response));
    this.current = current;
  }
}

async function readDeviceIP(response: Response, mac: string, expected?: string): Promise<DeviceIP | null> {
  if (response.status === 401) return null;
  if (response.status !== 200 && response.status !== 412) throw responseError(response, "deviceIP");
  // 已有绑定可能来自旧网段. 允许读回和解除, 新绑定按弹窗中读取的网段校验.
  const data = await readJSON<DeviceIP>(response, "deviceIP");
  if (!validMAC(data?.mac) || data.mac.toLowerCase() !== mac || !isRevision(data.revision) ||
    (data.ip !== "" && !validUnicastIPv4(data.ip)) || !Array.isArray(data.subnets) || !data.subnets.every(bounds)) {
    throw responseError(response, "deviceIP", 0);
  }
  const subnets = data.subnets.map(({ cidr, gateway }) => ({ cidr, gateway }));
  const state = { mac, ip: data.ip, revision: data.revision, subnets };
  if (response.status === 412 && expected !== undefined) throw new DeviceIPChanged(response, state);
  if (expected !== undefined && data.ip !== expected) throw responseError(response, "deviceIP", 0);
  return state;
}

export async function loadDeviceIP(mac: string, signal?: AbortSignal) {
  if (!validMAC(mac)) throw new SessionError(400, "deviceIP");
  mac = mac.toLowerCase();
  return readDeviceIP(await request(`${endpoint}?mac=${encodeURIComponent(mac)}`, "GET", undefined, signal), mac);
}

export async function saveDeviceIP({ mac, ip, revision, subnets }: DeviceIP) {
  if (!validMAC(mac) || !isRevision(revision) || (ip !== "" && !validUnicastIPv4(ip))) throw new SessionError(400, "deviceIP");
  if (deviceIPError(ip, subnets)) throw new SessionError(416, "deviceIP");
  mac = mac.toLowerCase();
  return readDeviceIP(await saveSystemSetting(endpoint, { mac, ip, revision }), mac, ip);
}
