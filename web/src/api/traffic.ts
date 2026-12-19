import { validMAC } from "./devices.ts";
import { readJSON, request, responseError, SessionError } from "./session.ts";
import { validRouterTime } from "./time.ts";

export type Bytes = { upload: number; download: number };

export interface DeviceTraffic {
  mac: string;
  start: string;
  // 依次为本期, 近 3 天, 近 7 天, 近 30 天和累计字节数.
  totals: Bytes[];
}

function validBytes(value: Bytes): boolean {
  return Number.isSafeInteger(value?.upload) && value.upload >= 0
    && Number.isSafeInteger(value.download) && value.download >= 0;
}

export async function loadTraffic(mac: string, signal?: AbortSignal): Promise<DeviceTraffic | null> {
  if (!validMAC(mac)) throw new SessionError(400, "traffic");
  const address = mac.toLowerCase();
  const response = await request(`/api/session/device-traffic?mac=${encodeURIComponent(address)}`, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "traffic");
  const data = await readJSON<DeviceTraffic>(response, "traffic");
  if (!validMAC(data?.mac) || data.mac.toLowerCase() !== address || !validRouterTime(data.start)
    || !Array.isArray(data.totals) || data.totals.length !== 5 || !data.totals.every(validBytes)) {
    throw responseError(response, "traffic", 0);
  }
  return { mac: address, start: data.start, totals: data.totals };
}

export function transferRate(prev: DeviceTraffic, next: DeviceTraffic, elapsedMs: number): Bytes | null {
  // 对同一设备同一统计周期取差值. 页面恢复或计数器重置后重新采样.
  if (prev.mac !== next.mac || Date.parse(prev.start) !== Date.parse(next.start)
    || !Number.isFinite(elapsedMs) || elapsedMs < 1 || elapsedMs > 120_000) return null;
  const upload = next.totals[0].upload - prev.totals[0].upload;
  const download = next.totals[0].download - prev.totals[0].download;
  if (upload < 0 || download < 0) return null;
  return { upload: upload * 1000 / elapsedMs, download: download * 1000 / elapsedMs };
}

const units = ["B", "KB", "MB", "GB", "TB"];

export function formatBytes(value: number): string {
  if (!Number.isFinite(value) || value < 0) return "-";
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return `${Number(value.toFixed(2))} ${units[unit]}`;
}
