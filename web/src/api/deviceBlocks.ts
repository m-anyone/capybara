import { validMAC } from "./devices.ts";
import { logRequestId, readJSON, request, responseError, saveSystemSetting, SessionError } from "./session.ts";

const endpoint = "/api/session/device-blocks";
type BlockedDevice = { mac: string; note: string };
export type DeviceBlocks = Map<string, string>;
export type DeviceBlockUpdate =
  | { mac: string; blocked: true; expectedBlocked: false; note: string }
  | { mac: string; blocked: false; expectedBlocked: true; expectedNote: string };

export function blockNoteError(note: string): string {
  // 先识别控制字符及孤立代理项, 再按 Unicode 码点统计去掉首尾空白后的长度.
  if (typeof note !== "string" || /[\p{Cc}\p{Cs}]/u.test(note)) return "请使用单行文本, 去掉控制字符";
  return [...note.trim()].length > 64 ? "备注最多 64 个字符" : "";
}

export class DeviceBlockChanged extends SessionError {
  readonly current: DeviceBlocks;

  constructor(response: Response, current: DeviceBlocks) {
    super(412, "deviceBlocks", logRequestId(response));
    this.current = current;
  }
}

async function readBlocks(response: Response, change?: DeviceBlockUpdate) {
  if (response.status === 401) return null;
  if (response.status !== 200 && !(change && response.status === 412)) throw responseError(response, "deviceBlocks");
  const data = await readJSON<{ devices: BlockedDevice[] }>(response, "deviceBlocks");
  if (!Array.isArray(data?.devices)) throw responseError(response, "deviceBlocks", 0);
  const blocks: DeviceBlocks = new Map();
  for (const row of data.devices) {
    if (!validMAC(row?.mac) || blockNoteError(row.note) || blocks.has(row.mac.toLowerCase())) {
      throw responseError(response, "deviceBlocks", 0);
    }
    blocks.set(row.mac.toLowerCase(), row.note.trim());
  }
  if (response.status === 412) throw new DeviceBlockChanged(response, blocks);
  if (change && blocks.get(change.mac) !== (change.blocked ? change.note : undefined)) {
    throw responseError(response, "deviceBlocks", 0);
  }
  return blocks;
}

export async function loadDeviceBlocks(signal?: AbortSignal) {
  return readBlocks(await request(endpoint, "GET", undefined, signal));
}

// 拉黑时保存独立备注. 取消时核对原备注, 防止误删另一端为同一 MAC 重新建立的限制.
export async function toggleDeviceBlock(mac: string, expectedBlocked: boolean, note: string) {
  if (!validMAC(mac) || typeof expectedBlocked !== "boolean" || blockNoteError(note)) throw new SessionError(400, "deviceBlocks");
  mac = mac.toLowerCase();
  const body: DeviceBlockUpdate = expectedBlocked
    ? { mac, blocked: false, expectedBlocked, expectedNote: note.trim() }
    : { mac, blocked: true, expectedBlocked, note: note.trim() };
  return readBlocks(await saveSystemSetting(endpoint, body), body);
}
