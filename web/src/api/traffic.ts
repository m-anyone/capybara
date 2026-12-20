import { isRevision } from "./revision.ts";
import { validMAC } from "./devices.ts";
import { readJSON, request, responseError, SessionError } from "./session.ts";
import { validRouterTime } from "./time.ts";
import { archiveIssue, type ArchiveIssue } from "./trafficArchive.ts";

export type Bytes = { upload: number; download: number };
type TrafficState = "ready" | "loading" | "incomplete";

export interface TrafficStorage {
  overdueDays?: number;
  lowSpaceBytes?: number;
}

export interface DeviceTraffic {
  mac: string;
  start: string;
  resetAt?: string;
  storage?: TrafficStorage;
  archiveIssue?: ArchiveIssue;
  // 依次为本期, 近 3 天, 近 7 天, 近 30 天和累计字节数.
  totals: [Bytes, ...(Bytes | null)[]];
  states: TrafficState[];
}

function validBytes(value: Bytes | null): value is Bytes {
  if (!value) return false;
  return Number.isSafeInteger(value.upload) && value.upload >= 0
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
    || !Array.isArray(data.totals) || data.totals.length > 5 || !validBytes(data.totals[0])
    || (data.states !== undefined && (!Array.isArray(data.states) || data.states[0] !== "ready"))) {
    throw responseError(response, "traffic", 0);
  }

  // 旧版响应默认各周期已就绪. 独立校验历史项, 用 null 区分占位值和有效的零流量.
  const totals: DeviceTraffic["totals"] = [data.totals[0]];
  const states: TrafficState[] = ["ready"];
  for (let i = 1; i < 5; i++) {
    const state = data.states === undefined ? "ready" : data.states[i];
    const value = data.totals[i];
    if (state === "ready" && validBytes(value)) {
      totals.push(value);
      states.push("ready");
    } else {
      totals.push(null);
      states.push(state === "loading" && i < data.totals.length ? "loading" : "incomplete");
    }
  }
  const result: DeviceTraffic = { mac: address, start: data.start, totals, states };
  if (data.resetAt !== undefined && validRouterTime(data.resetAt)) result.resetAt = data.resetAt;
  const issue = archiveIssue(data.archiveIssue);
  if (issue) result.archiveIssue = issue;
  // 两项告警独立校验. 分区可用空间为 0 时仍需提醒, 统计和速率照常更新.
  const { overdueDays, lowSpaceBytes } = data.storage ?? {};
  if (overdueDays !== undefined && Number.isSafeInteger(overdueDays) && overdueDays > 0) {
    result.storage = { overdueDays };
  }
  if (lowSpaceBytes !== undefined && Number.isSafeInteger(lowSpaceBytes) && lowSpaceBytes >= 0 && lowSpaceBytes < 4 * 1024 ** 2) {
    result.storage = { ...result.storage, lowSpaceBytes };
  }
  return result;
}

// 单独读取重置基准, 当天的 nlbwmon 数据损坏时也能确认重置.
export async function loadResetRevision(mac: string, signal?: AbortSignal): Promise<string | null> {
  if (!validMAC(mac)) throw new SessionError(400, "trafficReset");
  const response = await request(`/api/session/traffic-reset?mac=${encodeURIComponent(mac.toLowerCase())}`, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "trafficReset");
  const data = await readJSON<{ revision: string }>(response, "trafficReset");
  if (!isRevision(data?.revision)) throw responseError(response, "trafficReset", 0);
  return data.revision;
}

// 仅从设备的确认弹窗提交一次, 读取统计的自动重试只适用于 GET.
export async function resetTraffic(mac: string, revision: string): Promise<true | "pending" | null> {
  if (!validMAC(mac) || !isRevision(revision)) throw new SessionError(400, "trafficReset");
  const response = await request("/api/session/traffic-reset", "POST", { mac: mac.toLowerCase(), revision });
  if (response.status === 412 && response.headers.get("X-Capybara-Reset-Changed") === "1") {
    throw responseError(response, "resetChanged");
  }
  if (response.status === 401) return null;
  // 当天计数损坏时, 服务端已记录重置请求, 会在下一次有效采样时建立基线.
  if (response.status === 202) return "pending";
  if (response.status !== 204) throw responseError(response, "trafficReset", response.ok ? 0 : response.status);
  return true;
}

// 临时故障逐步延长重试间隔. 安装、启动和计费周期配置交由服务修复按钮处理.
export function trafficRetryDelay(status: number, attempt: number): number | null {
  return [0, 408, 429, 500, 503, 504].includes(status) ? Math.min(30_000, 2000 * 2 ** attempt) : null;
}

export function transferRate(prev: DeviceTraffic, next: DeviceTraffic, elapsedMs: number): Bytes | null {
  // 对同一设备同一统计周期取差值. 页面恢复或计数器重置后重新采样.
  if (prev.mac !== next.mac || prev.resetAt !== next.resetAt || Date.parse(prev.start) !== Date.parse(next.start)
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
