import { readJSON, request, responseError } from "./session.ts";
import { validUnicastIPv4 } from "./ipv4.ts";

export interface Device {
  mac: string;
  hostname: string;
  addresses: string[];
  // DHCP 预留地址独立于设备此刻正在使用的地址.
  fixedIp?: string;
  connection: "wifi" | "wired" | "unknown";
  interface: string;
  ssid: string;
  band?: string;
  signal: number | null;
  connectedSeconds: number | null;
}

const endpoint = "/api/session/devices";

export function validMAC(mac: string): boolean {
  // 以非零单播地址作为设备标识, 首字节最低位为 0.
  return typeof mac === "string" && /^(?:[a-f0-9]{2}:){5}[a-f0-9]{2}$/i.test(mac)
    && mac !== "00:00:00:00:00:00" && (Number.parseInt(mac.slice(0, 2), 16) & 1) === 0;
}

function readDevice(row: Device, response: Response): Device {
  if (!validMAC(row?.mac)
    || typeof row.hostname !== "string" || typeof row.interface !== "string" || typeof row.ssid !== "string"
    || (row.band !== undefined && typeof row.band !== "string")
    || (row.fixedIp !== undefined && !validUnicastIPv4(row.fixedIp))
    || !Array.isArray(row.addresses) || !row.addresses.every(value => typeof value === "string" && value.length > 0)
    || !["wifi", "wired", "unknown"].includes(row.connection)
    || (row.signal !== null && !Number.isSafeInteger(row.signal))
    || (row.connectedSeconds !== null && (!Number.isSafeInteger(row.connectedSeconds) || row.connectedSeconds < 0))) {
    throw responseError(response, "devices", 502);
  }
  // 只保留当前设备字段, 兼容旧版接口附带的备注.
  const device: Device = {
    mac: row.mac.toLowerCase(), hostname: row.hostname, addresses: row.addresses, connection: row.connection,
    interface: row.interface, ssid: row.ssid, signal: row.signal, connectedSeconds: row.connectedSeconds,
  };
  if (row.fixedIp !== undefined) device.fixedIp = row.fixedIp;
  if (row.band !== undefined) device.band = row.band;
  return device;
}

export async function loadDevices(signal?: AbortSignal): Promise<Device[] | null> {
  const response = await request(endpoint, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "devices");
  const devices = (await readJSON<{ devices: Device[] }>(response, "devices"))?.devices;
  if (!Array.isArray(devices)) throw responseError(response, "devices", 502);
  return devices.map(row => readDevice(row, response));
}
