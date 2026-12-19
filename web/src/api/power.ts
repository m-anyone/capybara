import { readJSON, request, responseError } from "./session.ts";
import { validRouterTime } from "./time.ts";

export interface PowerCycle {
  started: string;
  stopped: string | null;
  current: boolean;
}

function validCycle(cycle: PowerCycle): boolean {
  return typeof cycle?.current === "boolean" && validRouterTime(cycle.started)
    && (cycle.stopped === null || validRouterTime(cycle.stopped));
}

export async function loadPowerHistory(signal?: AbortSignal): Promise<PowerCycle[] | null> {
  const response = await request("/api/session/power-history", "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "power");
  const history = (await readJSON<{ history: PowerCycle[] }>(response, "power"))?.history;
  if (!Array.isArray(history) || history.length > 10 || !history.every(validCycle)) throw responseError(response, "power", 502);
  return history;
}

// 用带偏移的绝对时刻计算时长, 历史关机时间缺失或设备校时导致时钟回退时保留空值.
export function runningSeconds(cycle: PowerCycle, now: number): number | null {
  if (!cycle.current && cycle.stopped === null) return null;
  const end = cycle.stopped === null ? now : Date.parse(cycle.stopped);
  const seconds = Math.floor((end - Date.parse(cycle.started)) / 1000);
  return seconds >= 0 ? seconds : null;
}
