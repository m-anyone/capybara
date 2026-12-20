import { modules, type LogEntry, type DebugState } from "../api/logs.ts";

export interface Filters { level: string; module: string; search: string }
export const allLogs: Filters = { level: "all", module: "all", search: "" };

export function filterLogs(entries: LogEntry[], filters: Filters) {
  const text = filters.search.trim().toLowerCase();
  return entries.filter(row =>
    (filters.level === "all" || filters.level === row.level) &&
    (filters.module === "all" || filters.module === row.module) &&
    (!text || [modules[row.module], ...Object.values(row)]
      .some(value => String(value).toLowerCase().includes(text))),
  );
}

// 以服务端两个时间的差值为准, 浏览器只计算收到响应后的经过时间.
export function debugRemaining(state: DebugState, elapsedMs: number) {
  return state.debugUntil
    ? Math.max(0, Math.ceil((Date.parse(state.debugUntil) - Date.parse(state.serverTime) - elapsedMs) / 1000))
    : 0;
}

export function logLines(entries: LogEntry[]) {
  return entries.map(row => JSON.stringify(row)).join("\n");
}
