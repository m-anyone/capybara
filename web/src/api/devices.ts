import { logRequestId, readJSON, request, responseError, SessionError } from "./session.ts";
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
  note: string;
}

type DeviceNote = Pick<Device, "mac" | "note">;
const endpoint = "/api/session/devices";

export function validMAC(mac: string): boolean {
  // 以非零单播地址作为设备标识, 首字节最低位为 0.
  return typeof mac === "string" && /^(?:[a-f0-9]{2}:){5}[a-f0-9]{2}$/i.test(mac)
    && mac !== "00:00:00:00:00:00" && (Number.parseInt(mac.slice(0, 2), 16) & 1) === 0;
}

export function noteError(note: string): string {
  // 先识别控制字符及孤立代理项, 再按 Unicode 码点统计去掉首尾空白后的长度.
  if (typeof note !== "string" || /[\p{Cc}\p{Cs}]/u.test(note)) return "请使用单行文本, 去掉控制字符";
  return [...note.trim()].length > 64 ? "备注最多 64 个字符" : "";
}

function readDevice(row: Device, response: Response): Device {
  if (!validMAC(row?.mac) || noteError(row.note)
    || typeof row.hostname !== "string" || typeof row.interface !== "string" || typeof row.ssid !== "string"
    || (row.band !== undefined && typeof row.band !== "string")
    || (row.fixedIp !== undefined && !validUnicastIPv4(row.fixedIp))
    || !Array.isArray(row.addresses) || !row.addresses.every(value => typeof value === "string" && value.length > 0)
    || !["wifi", "wired", "unknown"].includes(row.connection)
    || (row.signal !== null && !Number.isSafeInteger(row.signal))
    || (row.connectedSeconds !== null && (!Number.isSafeInteger(row.connectedSeconds) || row.connectedSeconds < 0))) {
    throw responseError(response, "devices", 502);
  }
  return { ...row, mac: row.mac.toLowerCase(), note: row.note.trim() };
}

export async function loadDevices(signal?: AbortSignal): Promise<Device[] | null> {
  const response = await request(endpoint, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "devices");
  const devices = (await readJSON<{ devices: Device[] }>(response, "devices"))?.devices;
  if (!Array.isArray(devices)) throw responseError(response, "devices", 502);
  return devices.map(row => readDevice(row, response));
}

export class DeviceNoteChanged extends SessionError {
  readonly current: string;

  constructor(response: Response, current: string) {
    super(412, "saveDeviceNote", logRequestId(response));
    this.current = current;
  }
}

export async function saveDeviceNote(mac: string, note: string, expectedNote: string): Promise<DeviceNote | null> {
  if (!validMAC(mac) || noteError(note) || noteError(expectedNote)) throw new SessionError(400, "saveDeviceNote");
  const body = { mac: mac.toLowerCase(), note: note.trim(), expectedNote: expectedNote.trim() };
  const response = await request(endpoint, "PUT", body);
  if (response.status === 401) return null;
  if (!response.ok && response.status !== 412) throw responseError(response, "saveDeviceNote");
  // 冲突时只信任与目标 MAC 一致的备注, 设备离线后同样可供用户核对.
  const saved = await readJSON<DeviceNote>(response, "saveDeviceNote");
  if (!validMAC(saved?.mac) || saved.mac.toLowerCase() !== body.mac || noteError(saved.note)) throw responseError(response, "saveDeviceNote", 502);
  const current = saved.note.trim();
  if (response.status === 412) throw new DeviceNoteChanged(response, current);
  if (current !== body.note) throw responseError(response, "saveDeviceNote", 502);
  return { mac: body.mac, note: current };
}
