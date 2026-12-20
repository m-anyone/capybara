import { validMAC } from "./devices.ts";
import { readJSON, request, responseError, SessionError } from "./session.ts";

export interface RateLimit {
  upload: number;
  download: number;
}

export interface DeviceLimit extends RateLimit {
  mac: string;
}

export interface DeviceLimitUpdate extends DeviceLimit {
  expected: RateLimit;
}

export interface DeviceLimits {
  limits: DeviceLimit[];
  offloading: boolean;
  active: boolean;
}

const endpoint = "/api/session/device-limits";

function validKbps(value: number): boolean {
  return Number.isInteger(value) && value >= 0 && value <= 10_000_000;
}

export function validRateLimit(limit: RateLimit): boolean {
  return validKbps(limit?.upload) && validKbps(limit.download);
}

// 输入单位为 Mbps. 分别换算整数和小数部分, 保证 0.001 Mbps 正好对应 1 Kbps.
export function parseMbps(input: string): number | null {
  const text = input.trim();
  if (!text) return 0;
  const match = /^(\d*)(?:\.(\d{1,3}))?$/.exec(text);
  if (!match) return null;
  const kbps = Number(match[1]) * 1000 + Number((match[2] ?? "").padEnd(3, "0"));
  return validKbps(kbps) ? kbps : null;
}

export function formatMbps(kbps: number): string {
  return kbps ? String(kbps / 1000) : "";
}

function checkedLimit(row: DeviceLimit, response?: Response): DeviceLimit {
  if (!validMAC(row?.mac) || !validRateLimit(row)) {
    throw response ? responseError(response, "limits", 0) : new SessionError(400, "limits");
  }
  return { mac: row.mac.toLowerCase(), upload: row.upload, download: row.download };
}

async function readLimits(response: Response): Promise<DeviceLimits | null> {
  if (response.status === 401) return null;
  if (response.status !== 200) throw responseError(response, "limits");
  const data = await readJSON<DeviceLimits>(response, "limits");
  if (!Array.isArray(data?.limits) || typeof data.offloading !== "boolean" || typeof data.active !== "boolean") {
    throw responseError(response, "limits", 0);
  }
  const limits = data.limits.map(row => checkedLimit(row, response));
  if (new Set(limits.map(row => row.mac)).size !== limits.length) throw responseError(response, "limits", 0);
  return { limits, offloading: data.offloading, active: data.active };
}

export async function loadLimits(signal?: AbortSignal): Promise<DeviceLimits | null> {
  return readLimits(await request(endpoint, "GET", undefined, signal));
}

export async function saveLimit(limit: DeviceLimit, expected: DeviceLimit): Promise<DeviceLimits | null> {
  // 只核对目标设备的原始速率. 双向均为 0 表示无限速.
  const next = checkedLimit(limit);
  const { mac, upload, download } = checkedLimit(expected);
  if (mac !== next.mac) throw new SessionError(400, "limits");
  const body: DeviceLimitUpdate = { ...next, expected: { upload, download } };
  return readLimits(await request(endpoint, "PUT", body, AbortSignal.timeout(60_000)));
}
